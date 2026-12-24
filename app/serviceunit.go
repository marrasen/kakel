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
	"slices"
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
	path := filepath.Join(s.unitDir, ServiceName)
	// A line with only some flags, as -hub-at, changes those: the others
	// the service had stay.
	args, kept, err := keptFlags(path, args)
	if err != nil {
		return err
	}
	if opts.serve.hub == 0 {
		if args, kept, err = withoutHub(args, kept); err != nil {
			return err
		}
	}
	if len(kept) > 0 {
		if opts, err = ParseOptions(args); err != nil {
			return fmt.Errorf("kakel -serve -install, with %s from the service before: %w. %s", wordsAnd(kept), err, takeAway)
		}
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
		// Said before the wait too: who reads it after may no longer have
		// this SSH session, as the join goes on without it.
		if on, err := s.lingers(); err != nil || !on {
			_, _ = fmt.Fprintf(out, "When this computer is in the network: its service stops when you log out. To keep it running, type this once, then or now in another terminal:\n\n  %s\n\n", sysunit.Linger)
		}
		// It waits until somebody lets this computer in.
		if err := joinAtInstall(ctx, out, s.root, opts.networkJoin); err != nil {
			return err
		}
	}
	// One written by hand is kept beside it, and not written over.
	if bak, err := keepHandWritten(path); err != nil {
		return fmt.Errorf("couldn't keep the %s that was there, so nothing changed: %w", ServiceName, err)
	} else if bak != "" {
		_, _ = fmt.Fprintf(out, "The %s that was there wasn't kakel's own: kept it as %s.\n", ServiceName, bak)
	}
	// Only the user may read it: -relay's URL holds the relay's secret
	if err := os.WriteFile(path, []byte(serviceUnit(s.exe, args)), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "Wrote %s.\n", path)
	if len(kept) > 0 {
		// By name alone: -relay's URL holds a secret.
		_, _ = fmt.Fprintf(out, "Kept from the service before: %s. %s.\n", strings.Join(kept, ", "), takeAway)
	}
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
		_, _ = fmt.Fprintf(out, "Started it. It stops when you log out. To keep it running, type this once:\n\n  %s\n\n", sysunit.Linger)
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

// serviceDescription is the Description of the unit kakel writes.
const serviceDescription = "kakel, serving this computer's shells"

// keptFlags is args with the flags the unit at path runs with and args
// doesn't give again, and the names of those, as -show: an install with only
// some flags changes those alone. With no unit there, or one kakel didn't
// write, it is args. One it can't read is refused, rather than written anew
// from args alone.
func keptFlags(path string, args []string) (merged, kept []string, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return args, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("kakel -serve -install: couldn't read the service there is: %w", err)
	}
	unit := string(b)
	if !strings.Contains(unit, "\nDescription="+serviceDescription+"\n") {
		return args, nil, nil
	}
	refused := func(why string) ([]string, []string, error) {
		return nil, nil, fmt.Errorf("kakel -serve -install: couldn't read the options of the service there is, in %s: %s. Give them all again after deleting it", path, why)
	}
	var line string
	for l := range strings.SplitSeq(unit, "\n") {
		if v, ok := strings.CutPrefix(l, "ExecStart="); ok {
			line = v
		}
	}
	words, ok := sysunit.Words(line)
	if !ok {
		return refused("its ExecStart line isn't one kakel wrote")
	}
	before, err := flagWords(words[1:])
	if err != nil {
		return refused(err.Error())
	}
	// Every flag given again, also one whose value starts with a dash.
	named := map[string]bool{}
	for _, a := range args {
		if a == "--" {
			break
		}
		if name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "="); strings.HasPrefix(a, "-") && name != "" {
			named[name] = true
		}
	}
	merged = slices.Clone(args)
	for _, f := range before {
		if named[f.name] {
			continue
		}
		merged = append(merged, f.words...)
		if !slices.Contains(kept, "-"+f.name) {
			kept = append(kept, "-"+f.name)
		}
	}
	return merged, kept, nil
}

// takeAway says how an option the service had is taken away.
const takeAway = "To take one away, give it empty, as -show=, as 0 where it is a port, as -hub=0, or =false, as -home=false"

// withoutHub is args and kept less the hub's flags, where args say -hub=0: the
// service is to run no hub any more. Otherwise it is both as they are.
func withoutHub(args, kept []string) (rest, still []string, err error) {
	fs, err := flagWords(args)
	if err != nil {
		return nil, nil, err
	}
	for _, f := range fs {
		if f.name != "hub" {
			continue
		}
		// The last one counts, as the flags are read.
		n := f.words[len(f.words)-1]
		if _, v, eq := strings.Cut(n, "="); eq {
			n = v
		}
		if port, err := strconv.Atoi(n); err != nil || port != 0 {
			return args, kept, nil
		}
		hubs := []string{"hub", "hub-name", "hub-tcp"}
		for _, w := range fs {
			if !slices.Contains(hubs, w.name) {
				rest = append(rest, w.words...)
			}
		}
		return rest, slices.DeleteFunc(slices.Clone(kept), func(k string) bool { return slices.Contains(hubs, k[1:]) }), nil
	}
	return args, kept, nil
}

// flagWord is a flag on a command line: its name, and its words, the flag
// with its value.
type flagWord struct {
	name  string
	words []string
}

// flagWords splits args into kakel's flags, and refuses anything else.
func flagWords(args []string) ([]flagWord, error) {
	fs := optionFlags(&Options{})
	var out []flagWord
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, _, eq := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") || a == "--" || name == "" {
			return nil, fmt.Errorf("%q is no flag", a)
		}
		f := fs.Lookup(name)
		if f == nil {
			return nil, fmt.Errorf("-%s is no flag of this kakel", name)
		}
		w := flagWord{name: name, words: []string{a}}
		yesNo, _ := f.Value.(interface{ IsBoolFlag() bool })
		if !eq && (yesNo == nil || !yesNo.IsBoolFlag()) {
			if i+1 >= len(args) {
				return nil, fmt.Errorf("-%s has no value", name)
			}
			i++
			w.words = append(w.words, args[i])
		}
		out = append(out, w)
	}
	return out, nil
}

// kakelsUnit reports whether unit is one kakel wrote, by this version or an
// older one, and nobody changed by hand: what kakel would write, by any of
// its templates, for the command line on the unit's own ExecStart line. Flags
// added there by hand are kept as kakel writes it again (keptFlags); a value
// changed by hand, or a line added, makes it one to keep.
func kakelsUnit(unit string) bool {
	var line string
	for l := range strings.SplitSeq(unit, "\n") {
		if v, ok := strings.CutPrefix(l, "ExecStart="); ok {
			line = v
		}
	}
	words, ok := sysunit.Words(line)
	if !ok || len(words) == 0 {
		return false
	}
	exec := sysunit.ExecStart(words[0], words[1:])
	// As the line is written again, quoted as kakel quotes now.
	unit = strings.Replace(unit, "\nExecStart="+line+"\n", "\nExecStart="+exec+"\n", 1)
	return slices.Contains(unitTemplates(exec), unit)
}

// unitTemplates are the units kakel wrote, this version and older ones, with
// exec as their ExecStart line.
func unitTemplates(exec string) []string {
	head := "[Unit]\nDescription=" + serviceDescription + "\n"
	online := "Wants=network-online.target\nAfter=network-online.target\n"
	service := "\n[Service]\nExecStart=" + exec + "\nRestart=on-failure\nRestartSec=5\n"
	kill := "KillMode=process\n"
	install := "\n[Install]\nWantedBy=default.target\n"
	return []string{
		head + service + kill + install,          // now
		head + online + service + kill + install, // once the holder came
		head + online + service + install,        // at first
	}
}

// keepHandWritten moves the unit at path aside when kakel didn't write it, or
// somebody changed it by hand: to path.bak, or path.bak.1, .bak.2 and on where
// one is there already, as an older one is never written over. It returns
// where it went, "" when nothing was moved. systemd reads no unit by those
// names.
func keepHandWritten(path string) (string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if kakelsUnit(string(b)) {
		return "", nil
	}
	for n := 0; ; n++ {
		bak := path + ".bak"
		if n > 0 {
			bak += "." + strconv.Itoa(n)
		}
		if _, err := os.Lstat(bak); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		// A link, so a .bak that came meanwhile isn't written over either.
		if err := os.Link(path, bak); errors.Is(err, os.ErrExist) {
			continue
		} else if err != nil {
			return "", err
		}
		return bak, os.Remove(path)
	}
}

// serviceUnit is the unit that runs exe with args, less -install, -allow, -network-join and -join.
func serviceUnit(exe string, args []string) string {
	return "[Unit]\nDescription=" + serviceDescription + "\n\n" +
		"[Service]\nExecStart=" + sysunit.ExecStart(exe, unitArgs(args)) + "\nRestart=on-failure\nRestartSec=5\n" +
		// A restart stops kakel alone: the holder and its shells go on
		"KillMode=process\n\n" +
		"[Install]\nWantedBy=default.target\n"
}

// unitArgs is args less -install, which the unit does not do again, -allow, whose keys are let in once rather than
// again at every start, and -network-join, whose invite is spent once the join starts at install, also given as -join.
func unitArgs(args []string) []string {
	return sysunit.Strip(args, []string{"install"}, []string{"allow", "network-join", "join"})
}
