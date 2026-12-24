package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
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
	// journal is what the service wrote in its log since from.
	journal func(from time.Time) (string, error)
	// settles is how long the service is watched after it started: one
	// that can't run ends within a moment.
	settles time.Duration
}

// InstallService lets in the keys -allow names, joins the network
// -network-join names and waits to be let in, makes the hub -hub names and prints its line,
// writes the systemd user unit that runs kakel -serve with args, the
// command line less -install, -allow and -network-join, and starts it.
// It says on out what it did, and prints one sudo line when the service
// would stop as the user logs out.
func InstallService(ctx context.Context, out io.Writer, opts Options, args []string) error {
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
	return installService(ctx, out, opts, args, serviceSetup{exe: exe, unitDir: dir, root: root, allowedAt: allowedAt,
		systemctl: runSystemctl, lingers: userLingers, journal: serviceJournal, settles: 4 * time.Second})
}

func installService(ctx context.Context, out io.Writer, opts Options, args []string, s serviceSetup) error {
	defer outlivesItsTerminal()()
	if err := os.MkdirAll(s.unitDir, 0o755); err != nil {
		return err
	}
	if opts.serve.hub != 0 {
		// First, so one that can't run leaves everything as it is. Its
		// line is made here, and printed where the user is: the service
		// finds the same at its start, and prints it no more.
		if err := hubAtInstall(out, s, opts.serve); err != nil {
			return err
		}
	}
	if err := allowKeyFiles(s.allowedAt, opts.serve.allow); err != nil {
		return err
	}
	linger := func() { sayLinger(out, s) }
	if opts.networkJoin != "" {
		// It waits until somebody lets this computer in.
		if err := joinAtInstall(ctx, out, s.root, opts.networkJoin); err != nil {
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
	began := time.Now()
	for _, step := range [][]string{{"daemon-reload"}, {"enable", name}, {"restart", name}} {
		if said, err := s.systemctl(step...); err != nil {
			err = fmt.Errorf("systemctl --user %s: %w", strings.Join(step, " "), withSaid(err, said))
			_, _ = fmt.Fprintf(out, "\nIt didn't start. To start it, now and with the computer:\n\n"+
				"  systemctl --user daemon-reload\n  systemctl --user enable --now %s\n\n", name)
			linger()
			// Why is said, and logged, once: as kakel ends with it.
			return fmt.Errorf("kakel -serve -install: the service is written, but didn't start: %w", err)
		}
	}
	if why := s.ended(name, began); why != "" {
		_, _ = fmt.Fprintf(out, "\nIt starts with the computer, but it doesn't run now. Read what it says:\n\n  journalctl --user -u %s\n\n"+
			"Once that is put right, start it again:\n\n  systemctl --user restart %s\n\n", name, name)
		return fmt.Errorf("kakel -serve -install: the service is written, but it ended as it started: %s", why)
	}
	// It starts with the computer only where the user's services run
	// with nobody logged in: else the sudo line says how, after this.
	if on, err := s.lingers(); err == nil && on {
		_, _ = fmt.Fprintf(out, "Started it, and it starts with the computer.\n\n")
	} else {
		if err != nil {
			log.Printf("kakel -serve -install: couldn't tell whether the service keeps running after you log out: %v", err)
		}
		_, _ = fmt.Fprintf(out, "Started it. It stops when you log out. To keep it running, and have it start with the computer, type this once:\n\n  %s\n\n", sysunit.Linger)
	}
	if opts.serve.hub != 0 {
		for _, say := range firewallCheck(ctx, opts.serve.hub, opts.serve.hubTCP) {
			_, _ = fmt.Fprintf(out, "%s\n\n", say)
		}
	}
	_, _ = fmt.Fprintf(out, "Read what it says:\n\n  journalctl --user -u %s\n", name)
	return nil
}

// outlivesItsTerminal has kakel go on as the SSH connection or the terminal it was
// started in closes, until what it returns is called: what it prints then goes
// nowhere, where it would end it. An install that waits to be let in is to go on.
func outlivesItsTerminal() (stop func()) {
	// Taken in, not ignored: a program started from here, as systemctl, would
	// inherit that.
	gone := make(chan os.Signal, 1)
	signal.Notify(gone, syscall.SIGPIPE, syscall.SIGHUP)
	return func() { signal.Stop(gone) }
}

// ended watches the service name, started at began, for a moment, and
// says why it ended, "" when it still runs. systemd takes a program as
// started once it runs, also one that finds its port taken and ends.
func (s serviceSetup) ended(name string, began time.Time) string {
	const looks = 8
	state := ""
	for range looks {
		time.Sleep(s.settles / looks)
		// It ends with an error for any state but active, and says the
		// state all the same.
		said, err := s.systemctl("is-active", name)
		if state = strings.TrimSpace(said); state == "" && err != nil {
			state = err.Error()
		}
		if state != "active" {
			break
		}
	}
	if state == "active" {
		return ""
	}
	said, err := s.journal(began)
	if err != nil {
		return fmt.Sprintf("systemd says it is %s, and its log can't be read: %v", state, err)
	}
	// What ends kakel is the last it says of itself.
	why := ""
	for l := range strings.Lines(said) {
		if _, after, ok := strings.Cut(l, "kakel -serve: "); ok {
			why = strings.TrimSpace(after)
		}
	}
	if why == "" {
		return "systemd says it is " + state
	}
	return why
}

// serviceJournal is what the service wrote in the journal since from.
func serviceJournal(from time.Time) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "journalctl", "--user", "-u", ServiceName, "--since", fmt.Sprintf("@%d.%06d", from.Unix(), from.Nanosecond()/1000),
		"-o", "cat", "--no-pager").CombinedOutput()
	if err != nil {
		return "", withSaid(err, string(b))
	}
	return string(b), nil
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
	_, _ = fmt.Fprintf(out, "The service stops when you log out. To keep it running, type this once:\n\n  %s\n\n", sysunit.Linger)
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
// unless a network has it already. A laptop's or desktop's hub, one that
// another kakel runs, and a port in use are refused before anything is
// written; the service of an install before may run it, as it is started
// again with what is written here.
func hubAtInstall(out io.Writer, s serviceSetup, o serveOptions) error {
	m, err := hubMember(s.root)
	if err != nil {
		return fmt.Errorf("-hub: %w", err)
	}
	dir := filepath.Join(s.root, "hub")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("-hub: couldn't make the hub's folder: %w", err)
	}
	has := hubKept{}
	lock, err := lockHub(dir)
	switch {
	case err == nil:
		defer unlockHub(lock)
	case errors.Is(err, errHubLocked) && s.runs(hubLockedBy(dir)):
		// The service's own ports are free once it stops.
		has = loadHubKept(dir)
	default:
		return fmt.Errorf("-hub: %w", err)
	}
	if has.Port != o.hub {
		if err := relay.HubPortFree(o.hub); err != nil {
			return hubPortWords("UDP", o.hub, err)
		}
	}
	if o.hubTCP && (has.Port != o.hub || !has.TCP) {
		ln, err := net.Listen("tcp", ":"+strconv.Itoa(o.hub))
		if err != nil {
			return hubPortWords("TCP", o.hub, err)
		}
		_ = ln.Close()
	}
	if err := keepHubFlags(dir, o); err != nil {
		return fmt.Errorf("-hub: couldn't keep the hub's settings: %w", err)
	}
	if m != nil && !m.Joined() {
		_, _ = fmt.Fprintln(out, "kakel is still joining its network: once it is in, kakel -hub-claim prints the line that adds its hub.")
		return nil
	}
	l, _, err := hubLineAt(s.root)
	switch {
	case errors.Is(err, relay.ErrHubClaimed):
		_, _ = fmt.Fprintf(out, "The hub on UDP port %d belongs to a network already.\n", o.hub)
		hubInstallDiffers(out, m, o)
		return nil
	case err != nil:
		return fmt.Errorf("-hub: %w", err)
	}
	printHubLine(out, l, m != nil)
	if why := hubNowhere(l); why != "" {
		_, _ = fmt.Fprintf(out, "\n%s.\n", why)
	}
	_, _ = fmt.Fprintln(out)
	return nil
}

// hubInstallDiffers prints what o says of the hub that m's network
// doesn't have for it.
func hubInstallDiffers(out io.Writer, m *netmember.Member, o serveOptions) {
	if m == nil {
		return
	}
	r, err := m.Roster()
	if err != nil {
		log.Printf("hub: read the network: %v", err)
		return
	}
	for _, rl := range r.Relays {
		if rl.Hub != nil && rl.Hub.Device == m.Told().Device {
			for _, say := range hubDiffers(rl, o) {
				_, _ = fmt.Fprintf(out, "%s.\n", capital(say))
			}
		}
	}
}

// runs reports whether pid is the service's kakel.
func (s serviceSetup) runs(pid int) bool {
	if pid == 0 {
		return false
	}
	said, err := s.systemctl("show", strings.TrimSuffix(ServiceName, ".service"), "--property=MainPID", "--value")
	return err == nil && strings.TrimSpace(said) == strconv.Itoa(pid)
}

// hubPortWords says why the hub can't have port.
func hubPortWords(kind string, port int, err error) error {
	if relay.PortTaken(err) {
		return fmt.Errorf("-hub: %s port %d is in use by another program, or by kakel of another user on this computer. "+
			"Close it, or give -hub another port", kind, port)
	}
	return fmt.Errorf("-hub: couldn't listen on %s port %d: %w", kind, port, err)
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
