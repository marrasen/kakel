package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/marrasen/kakel/internal/quiet"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/install"
	"github.com/marrasen/gunim/text"
	"github.com/marrasen/kakel/mcp"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"

	"github.com/marrasen/kakel/glyph"
	"github.com/marrasen/kakel/vt"
)

// Options are what the command line asks for.
type Options struct {
	fontSize   float64
	command    string
	scrollback int
	ssh        string
	fontFiles  string
	fontFamily string
	listFonts  bool
	version    bool
	asMCP      bool
	stats      bool
	shot       string
	// launcher opens the launcher, in the kakel running when there is
	// one, for a key the desktop binds where kakel can take none.
	launcher bool
	// tray starts kakel in the tray, with no window, as it does with
	// the computer; quit ends the kakel running. Installing is
	// gunim's: see Installer.
	tray, quit bool
	// files is the folder to open in a file manager window, with
	// filesSet, as Windows asks for a folder opened anywhere once kakel
	// opens them: "" for home.
	files    string
	filesSet bool
	// join is the link to a shared window to join as a guest, with
	// -join or alone on the command line, in the kakel running if there
	// is one.
	join string
	// networkJoin is an invite into a network of the user's own kakels,
	// as a kakel://network link or its one line, for -network-join or a
	// kakel://network link the system started kakel with.
	networkJoin string
	// networkTyped says the invite came by -network-join, typed on the
	// command line, which joins at once. One from a link only fills the
	// Join form and asks first: a web page can hand kakel a link.
	networkTyped bool
	// sizeSet says -font-size was given, which the size kept from last
	// time does not overrule.
	sizeSet bool
	// serve runs kakel as a service with no window; see Serves.
	serve serveOptions
	// hubClaim prints the line of the hub kakel -serve -hub runs again,
	// and exits.
	hubClaim bool
	// acceptHub asks about the new hub that waits for a yes here, and
	// exits.
	acceptHub bool
	// leaveNetwork has this server leave its network, and exits.
	leaveNetwork bool
}

// errLinkRefused says kakel was started for a link it does not open. It
// says nothing of the link, nor of the rest of the command line.
var errLinkRefused = errors.New("kakel was started for a link it does not open")

// linkStarts is what tells a command line the system started kakel with
// for a link: kakel's link schemes, as the installer registers them.
var linkStarts = install.App{Schemes: []install.Scheme{kakelLinks}}

// StartedForLink reports whether kakel was started for a kakel link, as
// the system starts it: -join, and then a kakel link, whole or split.
// ReadCommandLine then reads no options, and kakel quits on a link it
// refuses. -join with anything else after it, as typed by hand, is an
// option like the others.
func StartedForLink(args []string) bool {
	return linkStarts.SchemeStart(args) && len(args) >= 2 && isKakelLink(args[1])
}

// ReadCommandLine reads kakel's command line, as kakel was started with
// it or as a kakel started meanwhile hands it over. One the system
// started kakel with for a kakel link is read by gunim's SchemeLink
// alone, never as options: Windows pastes the link into the command line
// as it comes, and a link with a quote in it arrives split, the rest as
// further options. Such a command line is -join and the link, and
// nothing else; any other is errLinkRefused. Every other command line is
// ParseOptions', -join and a share link typed by hand too.
func ReadCommandLine(args []string) (Options, error) {
	if !StartedForLink(args) {
		return ParseOptions(args)
	}
	link, ok := linkStarts.SchemeLink(args)
	if !ok {
		return Options{}, errLinkRefused
	}
	if relay.IsNetworkLink(link) {
		// An invite into a network: Settings › Network joins with it,
		// and says so if it needs a newer kakel.
		o, err := ParseOptions(nil)
		o.networkJoin = link
		return o, err
	}
	join, err := joinArg(link)
	if err != nil {
		return Options{}, errLinkRefused
	}
	// What a plain start has, with nothing read but the link.
	o, err := ParseOptions(nil)
	o.join = join
	return o, err
}

// ParseOptions reads the command line.
func ParseOptions(args []string) (Options, error) {
	var o Options
	fs := optionFlags(&o)
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if err := o.serve.check(fs); err != nil {
		return o, err
	}
	if o.serve.hub != 0 && o.networkJoin != "" {
		return o, errors.New("-hub and -network-join: claiming the hub with its line makes this kakel one of yours, so it needs no invite. Give one of them")
	}
	flags, joinSet := 0, false
	fs.Visit(func(f *flag.Flag) {
		flags++
		switch f.Name {
		case "join":
			joinSet = true
		case "network-join":
			o.networkTyped = true
		case "font-size":
			o.sizeSet = true
		case "files":
			o.filesSet = true
		}
	})
	if o.filesSet {
		o.files = folderArg(o.files)
	}
	if err := o.takeJoin(joinSet, flags, fs.Args()); err != nil {
		return o, err
	}
	o.fontSize = float64(fontSizeIn(float32(o.fontSize)))
	if o.fontFiles != "" && o.fontFamily != "" {
		return o, errors.New("-font and -font-family both name a typeface; use one")
	}
	if o.scrollback < 0 {
		return o, fmt.Errorf("-scrollback %d: a count of lines cannot be below zero", o.scrollback)
	}
	if o.shot != "" {
		if _, err := parseShot(o.shot); err != nil {
			return o, fmt.Errorf("-shot: %w", err)
		}
	}
	return o, nil
}

// takeJoin takes the link to join with: -join's, or a web address
// alone after the options, which has to be one. Joining takes nothing
// else: no other option, and nothing more after them. What -join names
// has to be a share link with its secret, and joinArg is the one gate
// for it. Other words after the options are let be, as they always
// were. No error says what was given, as a link carries its secret.
//
// flags counts the options given, and joinSet says -join is one.
func (o *Options) takeJoin(joinSet bool, flags int, rest []string) error {
	if joinSet && relay.IsNetworkLink(o.join) {
		// A network's invite handed to -join, as a kakel link is.
		o.networkJoin, o.join = o.join, ""
		return nil
	}
	if !joinSet {
		if len(rest) == 0 || !isWebAddress(rest[0]) {
			return nil
		}
		o.join = rest[0]
		rest = rest[1:]
		flags++
	}
	switch {
	case flags > 1:
		return errors.New("a link to a share is joined with no other option")
	case len(rest) > 0:
		return errors.New("only one link to a share may be given")
	}
	link, err := joinArg(o.join)
	if err != nil {
		if joinSet {
			return fmt.Errorf("-join: %w", err)
		}
		return err
	}
	o.join = link
	return nil
}

// isWebAddress reports whether s is written as a web address, which on
// the command line is a link to join with.
func isWebAddress(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

// printFonts writes the installed monospaced families and their styles,
// for -list-fonts.
func printFonts(w io.Writer) error {
	families, err := glyph.Monospaced()
	if err != nil {
		return err
	}
	if len(families) == 0 {
		_, _ = fmt.Fprintln(w, "no monospace font families found")
		return nil
	}
	names := map[glyph.Style]string{
		glyph.Regular: "regular", glyph.Bold: "bold",
		glyph.Italic: "italic", glyph.BoldItalic: "bold-italic",
	}
	for _, family := range families {
		styles := make([]string, 0, 4)
		for _, s := range family.Styles() {
			styles = append(styles, names[s])
		}
		_, _ = fmt.Fprintf(w, "%-34s %s\n", family.Name, strings.Join(styles, ", "))
	}
	return nil
}

// loadFontFiles reads the font files -font names, in the order regular,
// bold, italic, bold italic. A trailing style may be left out and an
// inner one left empty, which draws it from the regular face.
func loadFontFiles(list string) (glyph.Fonts, error) {
	var files glyph.Fonts
	into := []*[]byte{&files.Regular, &files.Bold, &files.Italic, &files.BoldItalic}
	paths := strings.Split(list, ",")
	if len(paths) > len(into) {
		return glyph.Fonts{}, fmt.Errorf("at most %d files, got %d", len(into), len(paths))
	}
	for i, path := range paths {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return glyph.Fonts{}, err
		}
		*into[i] = b
	}
	if files.Regular == nil {
		return glyph.Fonts{}, fmt.Errorf("the first file is the regular font and is required")
	}
	return files, nil
}

// applyOptions sets the program up as the command line asks, before
// the window opens its first pane.
func (a *app) applyOptions() error {
	o := a.opts
	if o.sizeSet {
		a.st.FontSize = float32(o.fontSize)
	}
	screen.ScrollbackLines = o.scrollback
	switch {
	case o.fontFiles != "":
		files, err := loadFontFiles(o.fontFiles)
		if err != nil {
			return fmt.Errorf("-font: %w", err)
		}
		faces, err := facesOf(files)
		if err != nil {
			return fmt.Errorf("-font: %w", err)
		}
		a.st.Font = Font{Name: "-font", Faces: faces}
		// A face named on the command line is for this run: the one
		// kept from last time waits for the next.
		a.keptFont = ""
	case o.fontFamily != "":
		a.keptFont = ""
		a.fixedFont = o.fontFamily
		if _, compiled := compiledIn(o.fontFamily); compiled {
			if err := a.setFont(o.fontFamily); err != nil {
				return fmt.Errorf("-font-family: %w", err)
			}
		}
	default:
		a.useKeptFont(false)
	}
	return nil
}

// openFirst opens the window's first pane: the user's shell here, a
// command run instead of it, or a shell on a server over SSH.
func (a *app) openFirst() error {
	switch {
	case a.opts.ssh != "":
		in := ConnectTo{Target: a.opts.ssh}
		// A saved server's name is that server, as Quick Connect takes
		// it.
		if a.book != nil {
			if h, ok := a.book.Lookup(strings.TrimSpace(a.opts.ssh)); ok && !h.Window {
				in = ConnectTo{Server: machines.ID(h.ID)}
			}
		}
		line := strings.TrimSpace(a.opts.command)
		if line == "" {
			return a.connect(in)
		}
		// -e with -ssh runs the command there, once connected.
		machine := in.Server
		if machine == "" {
			cfg, err := remote.ParseTarget(strings.TrimSpace(a.opts.ssh))
			if err != nil {
				return err
			}
			machine = a.machines.NewQuick(cfg.Target(), false)
			in.As = machine
		}
		return a.connectThen(in, func(err error) {
			if err != nil {
				return
			}
			if err := a.runCommand(RunCommand{Machine: machine, Line: line}); err != nil {
				a.failed("Couldn't run "+line+" on "+a.machines.Name(machine), err.Error())
			}
		})
	case strings.TrimSpace(a.opts.command) != "":
		// In the folder a command line handed over was started in.
		if err := a.runCommand(RunCommand{Line: a.opts.command, Dir: a.nextDir}); err != nil {
			return fmt.Errorf("-e %q: %w", a.opts.command, err)
		}
		return nil
	}
	return a.open("", Placement{})
}

// OneOfMany reports whether this kakel is one to hand its command line
// to a kakel already running: not one driving itself for screenshots,
// nor one told to run alone with KAKEL_ALONE=1.
func (o Options) OneOfMany() bool {
	return o.shot == "" && !o.serve.on && os.Getenv("KAKEL_ALONE") != "1"
}

// StartsInTray reports whether this kakel starts in the tray, with its
// first window never shown: as it does with the computer, and when it
// is started with nothing to do, as from its shortcut. A window opens
// from the tray, the launcher's key, or kakel started again. Where
// there is no tray to start in, a window shows after all.
func (o Options) StartsInTray() bool { return o.tray || o.bare() }

// bare reports whether this kakel was started with nothing to do: no
// command, no server, no launcher, no screenshots.
func (o Options) bare() bool {
	return o.command == "" && o.ssh == "" && !o.launcher && !o.filesSet && o.join == "" && o.shot == "" &&
		!o.quit && !o.asMCP && !o.listFonts && !o.version && !o.serve.on
}

// StartsHidden reports whether this kakel's first window opens hidden:
// one that starts in the tray.
func (o Options) StartsHidden() bool { return o.StartsInTray() }

// OpensFolder reports whether this kakel was started for a folder, and
// which: a window holding a file manager pane there, and nothing else.
func (o Options) OpensFolder() (string, bool) { return o.files, o.filesSet }

// Trays reports whether this kakel shows itself in the tray: one of
// many does, and one driving itself for screenshots does not.
func (o Options) Trays() bool { return o.shot == "" && !o.serve.on }

// ProgramName is what the window is called, before the focused
// terminal's title.
const ProgramName = "kakel"

// RunAlone does what opts asks for that opens no window: serving an
// agent program over MCP, or printing the fonts. It
// reports whether there was such a thing to do.
func RunAlone(ctx context.Context, opts Options) (bool, error) {
	switch {
	case opts.asMCP:
		// kakel's MCP server, for an agent program to start: it holds
		// nothing and reaches nothing until the agent gives it a code.
		return true, mcp.Run(ctx, os.Stdin, os.Stdout)
	case opts.version:
		quiet.ToParentConsole()
		_, err := fmt.Fprintln(os.Stdout, ProgramName, thisVersion())
		return true, err
	case opts.listFonts:
		quiet.ToParentConsole()
		return true, printFonts(os.Stdout)
	}
	return false, nil
}

// VersionAsked reports whether args begin by asking for the version,
// before they are read: a kakel just unpacked answers too, with no
// installer opened.
func VersionAsked(args []string) bool {
	return len(args) > 0 && (args[0] == "-version" || args[0] == "--version")
}

// HubClaimAsked reports whether args ask for the hub's line again, kakel
// -hub-claim, before they are read: it is typed on a server with no
// screen, so no installer window opens for it.
func HubClaimAsked(args []string) bool {
	return len(args) > 0 && (args[0] == "-hub-claim" || args[0] == "--hub-claim")
}

// AcceptHubAsked is HubClaimAsked for kakel -network-accept-hub.
func AcceptHubAsked(args []string) bool {
	return len(args) > 0 && (args[0] == "-network-accept-hub" || args[0] == "--network-accept-hub")
}

// NetworkLeaveAsked is HubClaimAsked for kakel -network-leave.
func NetworkLeaveAsked(args []string) bool {
	return len(args) > 0 && (args[0] == "-network-leave" || args[0] == "--network-leave")
}

// Quits says the command line only ends the kakel running, and opens
// nothing when none is.
func (o Options) Quits() bool { return o.quit }

// PrintsHubClaim says kakel only prints the line of its hub again, for
// kakel -hub-claim.
func (o Options) PrintsHubClaim() bool { return o.hubClaim }

// AcceptsHub says kakel only asks about a new hub, for
// kakel -network-accept-hub.
func (o Options) AcceptsHub() bool { return o.acceptHub }

// LeavesNetwork says kakel only has this server leave its network, for
// kakel -network-leave.
func (o Options) LeavesNetwork() bool { return o.leaveNetwork }

// ShowStats says to log how the window draws, each second.
func (o Options) ShowStats() bool { return o.stats }

// WindowPlace is where the window was as it last closed, for it to open
// there again, or nil the first time: for a start for a folder, where
// the last file manager window was, when one was. gunim moves it onto a
// screen when the one it was on is gone.
func (o Options) WindowPlace() *driver.Placement {
	path, err := settings.Path()
	if err != nil {
		return nil
	}
	s, err := settings.Load(path)
	if err != nil {
		return nil
	}
	w, ok := s.Window()
	if f, kept := s.FilesWindow(); o.filesSet && kept {
		w, ok = f, true
	}
	if !ok {
		return nil
	}
	return placementOf(&w)
}

// SystemTitleBar reports whether the settings give windows the system's
// title bar and frame, as they say now: read again for each window,
// so a change takes for the windows opened after it.
func (o Options) SystemTitleBar() bool {
	path, err := settings.Path()
	if err != nil {
		return false
	}
	s, err := settings.Load(path)
	if err != nil {
		return false
	}
	return s.SystemTitleBar()
}

// WindowSize is the first window's size: room for a terminal of the
// usual size, at the font size given or kept from last time, in the
// font it opens in.
func (o Options) WindowSize() geom.Size {
	size, family := defaultFontSize, o.fontFamily
	if path, err := settings.Path(); err == nil {
		if s, err := settings.Load(path); err == nil {
			if kept, ok := s.FontSize(); ok && !o.sizeSet {
				size = fontSizeIn(float32(kept))
			}
			if kept, ok := s.FontFamily(); ok && family == "" {
				family = kept
			}
		}
	}
	if o.sizeSet {
		size = float32(o.fontSize)
	}
	return firstSize(size, o.openFaces(family))
}

// openFaces are the faces the first window opens in: the files named
// by -font, or a family compiled in. A family installed here is found
// only after the window opens, so it opens in the default's size.
func (o Options) openFaces(family string) [4]*text.Face {
	if o.fontFiles != "" {
		if files, err := loadFontFiles(o.fontFiles); err == nil {
			if faces, err := facesOf(files); err == nil {
				return faces
			}
		}
		return defaultFont().Faces
	}
	settled, ok := compiledIn(family)
	if !ok {
		return defaultFont().Faces
	}
	faces, err := compiledFaces(settled)
	if err != nil {
		return defaultFont().Faces
	}
	return faces
}

// CaptureLog keeps what kakel logs for the window log to show, and
// still writes it to stderr.
func CaptureLog() { log.SetOutput(plainLog{windowLog}) }

// plainLog cleans each line on its way into the window log of anything
// a terminal would act on: the log is shown in a terminal pane, and is
// served to other windows, and a line may carry what a far end said.
type plainLog struct{ to io.Writer }

func (p plainLog) Write(b []byte) (int, error) {
	if _, err := p.to.Write([]byte(serve.Plain(string(b)))); err != nil {
		return 0, err
	}
	return len(b), nil
}

// folderArg is the folder a command line names, as Windows writes it for
// a folder opened anywhere: "C:\Users\me\." for C:\Users\me, the dot
// keeping a drive's backslash from escaping the closing quote. One
// written without it, "C:\" read as C:", loses the stray quote.
func folderArg(s string) string {
	s = strings.TrimSpace(strings.TrimSuffix(s, `"`))
	if s == "" {
		return ""
	}
	if strings.HasSuffix(s, ":") {
		// A drive: its root, not the folder it was last in.
		s += string(filepath.Separator)
	}
	return filepath.Clean(s)
}

// optionFlags is the command line's flags, read into o.
func optionFlags(o *Options) *flag.FlagSet {
	fs := flag.NewFlagSet(ProgramName, flag.ContinueOnError)
	fs.Float64Var(&o.fontSize, "font-size", float64(defaultFontSize), "font size in logical pixels")
	fs.StringVar(&o.command, "e", "",
		"run this command instead of the login shell; split on spaces, no quoting")
	fs.IntVar(&o.scrollback, "scrollback", vt.DefaultScrollback, "lines of history to keep")
	fs.StringVar(&o.ssh, "ssh", "",
		"connect to [user@]host[:port] over SSH instead of running a local shell")
	fs.StringVar(&o.fontFiles, "font", "",
		"font files to use instead of the bundled DejaVu Sans Mono, comma separated,"+
			" in the order regular,bold,italic,bold-italic")
	fs.StringVar(&o.fontFamily, "font-family", "",
		"use this installed monospace family instead of the bundled DejaVu Sans Mono")
	fs.BoolVar(&o.listFonts, "list-fonts", false, "print the installed monospace families and exit")
	fs.BoolVar(&o.version, "version", false, "print which kakel this is and exit")
	fs.BoolVar(&o.asMCP, "mcp", false,
		"serve this computer's panes to an agent over the Model Context Protocol,"+
			" on standard input and output, instead of opening a window")
	fs.BoolVar(&o.stats, "stats", os.Getenv("KAKEL_STATS") == "1",
		"say each second how many frames were drawn, on standard error")
	fs.BoolVar(&o.tray, "tray", false, "start in the tray, with no window, as kakel does with the computer")
	fs.StringVar(&o.files, "files", "",
		"open this folder in a file manager window, in the kakel already running if there is one; empty for home,"+
			" and a file opens its folder with the file selected")
	fs.StringVar(&o.join, "join", "",
		"join the share this link is to, in the Machines pane of the kakel already running if there is one;"+
			" a link alone on the command line does the same")
	fs.StringVar(&o.networkJoin, "network-join", "",
		"join your network of kakels with this invite, a kakel://network link made in Settings › Network › Add a computer;"+
			" with -serve, it prints four words to pick on the kakel that made the invite, and waits to be let in")
	fs.BoolVar(&o.quit, "quit", false, "end the kakel running, asking first as Exit does while anything is open")
	fs.BoolVar(&o.launcher, "launcher", false,
		"open the launcher, in the kakel already running if there is one;"+
			" bind this to a key where kakel cannot take one itself, as under Wayland")
	fs.StringVar(&o.shot, "shot", "",
		"drive the window through a script and write PNGs, then exit;"+
			" steps are wait:<ms> until:<text> key:<chord> type:<text>"+
			" shot:<file>, and for the pointer click:<x>,<y> (also rclick: mclick: dclick: move: down: up:),"+
			" drag:<x>,<y>,<x2>,<y2> and scroll:<x>,<y>,<notches>, with keys held as click:ctrl+<x>,<y>;"+
			" e.g. \"until:$ type:make key:Enter until:done shot:built.png\"")
	fs.BoolVar(&o.hubClaim, "hub-claim", false,
		"print again the line that claims the hub kakel -serve -hub runs here, kakelhub1., and exit: it stays good until it is used")
	fs.BoolVar(&o.acceptHub, "network-accept-hub", false,
		"show the new hub of your network that waits for a yes on this computer, ask whether you made it, and exit")
	fs.BoolVar(&o.leaveNetwork, "network-leave", false,
		"have this server leave its network: it says what is deleted here, asks first, and exits")
	o.serve.flags(fs)
	return fs
}
