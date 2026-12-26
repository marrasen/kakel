package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/serve"

	"github.com/pkg/sftp"

	"github.com/marrasen/kakel/ui/files"
	uiterm "github.com/marrasen/kakel/ui/term"
	"github.com/marrasen/kakel/vfs"
)

// Readers, on the program's side: reading files happens on goroutines
// of their own, and what they find is published for the window to show.

// Reader is what a reader pane shows: a file's lines.
type Reader struct {
	Path  string
	Lines []string
	// Cut says the file was longer than a reader holds.
	Cut bool
	Err string
	// Seq counts its reads.
	Seq int
	// Line is the line to show first, counted from 1, and 0 for the top.
	Line int
	// Name is the file's name, for telling its kind; Pic is it, read as
	// an image; SoFar is how much of it a read has got through.
	Name  string
	Pic   *files.Pic
	SoFar int64
	// Find opens the reader with its find bar open, as the scrollback
	// is opened, to be searched, and FindAgain counts the times it is
	// asked to open it again after.
	Find      bool
	FindAgain int
	// Of is the terminal pane whose scrollback the reader shows, which
	// reading again reads again; SaveAs is where a save is offered.
	Of, SaveAs string
	// Saves counts the reader's saves that have finished, and SaveErr
	// is why the last one failed, empty when it worked.
	Saves   int
	SaveErr string
	// Expect is how large the file was listed as, for the reader to say
	// how far a read has got of it, and 0 when nobody said.
	Expect int64
	// Gone says why a scrollback's reader has nothing left to read
	// again, its pane having closed.
	Gone string
	// Text says a file named as an image is read as lines: it was not
	// one.
	Text bool
}

// Intents for readers.
type (
	// ReadAgain reads a reader pane's file again: as lines with Text,
	// for a file named as an image that is not one.
	ReadAgain struct {
		Pane string
		Text bool
	}
	// SaveLines writes lines to a file at Path on this machine, for
	// the reader in Pane, which is told how it went.
	SaveLines struct {
		Pane, Path string
		Lines      []string
	}
	// OpenFiles opens a file manager pane at home on the machine of the
	// focused pane.
	OpenFiles struct{}
)

// Pane kinds.
const (
	KindTerminal = ""
	KindReader   = "reader"
)

// fsFor returns the filesystem of machine, "" for this computer, or
// nil for a server whose files are not open yet.
func (a *app) fsFor(machine machines.ID) vfs.FS {
	if machine == "" {
		if a.local == nil {
			a.local = vfs.NewLocal()
		}
		return a.local
	}
	return a.machines.Get(machine).Files
}

// openFiles opens a file manager pane at home on the focused pane's
// machine.
func (a *app) openFiles() error { return a.filesOn(a.filesKey(a.st.Focus), "") }

// KeptFarSep joins, in the kept form of a machine beyond a window, the
// window as it is kept and the window's name for the machine: how
// saved commands, tunnels and copies name where they run.
const KeptFarSep = "\x00"

// farFiles names the files on a machine a window reached, as a
// filesystem tells whose files it holds.
type farFiles struct {
	w    *machines.Window
	host string
}

// filesKey is the name the files a pane's program sees are kept under:
// its machine's, or for a pane attached from a window, running on a
// machine that window reached, that machine's through the window.
func (a *app) filesKey(id string) machines.ID {
	if host := a.farHost[id]; host != "" {
		return machines.FarID(a.machineOf(id), host)
	}
	return a.machineOf(id)
}

// paneOn files p under the machine a files key names: a window, for a
// machine that window reached, with the machine noted.
func (a *app) paneOn(key machines.ID, p Pane) Pane {
	if window, host, far := key.Far(); far {
		a.farHost[p.ID] = host
		p.Machine, p.On = window, host
		return p
	}
	p.Machine = key
	return p
}

// withFiles runs then with machine's files, on the program's goroutine,
// opening them first when they are not open: over a server's
// connection, or a window's, with SFTP, once for everything on it.
func (a *app) withFiles(machine machines.ID, then func(vfs.FS)) error {
	return a.withFilesOr(machine, then, func() {})
}

// withFilesOr is withFiles, running failed when the files could not be
// opened after it returned.
func (a *app) withFilesOr(machine machines.ID, then func(vfs.FS), failed func()) error {
	return a.withFilesHow(machine, then, func(err error) {
		failed()
		if err != nil {
			a.failed("Couldn't open the files on "+a.machines.Name(machine), err.Error())
		}
	}, false)
}

// withFilesHow is withFilesOr for a file manager window when quiet: it
// connects quietly, and failed hears why, nil where the connection
// said so itself, rather than kakel's windows.
func (a *app) withFilesHow(machine machines.ID, then func(vfs.FS), failed func(error), quiet bool) error {
	if c := a.machines.Get(machine).Conn; c != nil {
		// Its files came over the connection as it was saved then.
		if err := a.machines.SavedOtherwise(machine); err != nil {
			return err
		}
	}
	if f := a.fsFor(machine); f != nil {
		then(f)
		return nil
	}
	open := a.filesOpener(machine)
	if open == nil {
		if _, _, far := machine.Far(); !far && machine != machines.Local {
			// Not connected: connected to first.
			return a.dialAgainHow(machine, quiet, func(err error) {
				if err != nil {
					if quiet {
						failed(fmt.Errorf("couldn't connect to %s: %w", a.machines.Name(machine), err))
					} else {
						failed(nil)
					}
					return
				}
				if err := a.withFilesHow(machine, then, failed, quiet); err != nil {
					failed(err)
				}
			})
		}
		return fmt.Errorf("kakel is not connected to %s", a.machines.Name(machine))
	}
	opening := "files " + string(machine)
	a.say(opening, "Opening the files on "+a.machines.Name(machine)+"…")
	a.starting++
	go func() {
		f, err := open()
		a.events <- func() {
			a.starting--
			a.say(opening, "")
			if err != nil {
				failed(err)
				return
			}
			then(a.keepFiles(machine, f))
		}
	}()
	return nil
}

// filesOpener returns what opens a machine's files with SFTP over the
// connection this window has to it, a server's or a window's, or nil
// when it has none. What it returns runs on a goroutine of its own.
func (a *app) filesOpener(machine machines.ID) func() (vfs.FS, error) {
	// Named as the user knows it, in what goes wrong with its files.
	called := a.machines.Name(machine)
	if window, host, far := machine.Far(); far && a.machines.Get(window).Window != nil {
		w := a.machines.Get(window).Window
		return func() (vfs.FS, error) {
			files, err := w.Serve.FilesOn(host)
			if err != nil {
				return nil, fmt.Errorf("the files on %s: %w", called, err)
			}
			client, err := sftp.NewClientPipe(files, files)
			if err != nil {
				return nil, errors.Join(err, files.Close())
			}
			return vfs.NewSFTP(called, farFiles{w, host}, client, func() error { return errors.Join(client.Close(), files.Close()) }), nil
		}
	}
	if w := a.machines.Get(machine).Window; w != nil {
		// A kakel of the network reached through the relay: its files
		// get a stream of their own, so a copy doesn't queue behind
		// typing in the one connection.
		own := a.netFilesWindow(machine)
		return func() (vfs.FS, error) {
			if own != nil {
				got, err := filesOwnStream(called, w, own)
				if err == nil {
					return got, nil
				}
				log.Printf("the files on %s go over the window's own connection: %v", called, err)
			}
			files, err := w.Serve.Files()
			if err != nil {
				return nil, err
			}
			client, err := sftp.NewClientPipe(files, files)
			if err != nil {
				return nil, errors.Join(err, files.Close())
			}
			return vfs.NewSFTP(called, w, client, func() error { return errors.Join(client.Close(), files.Close()) }), nil
		}
	}
	if conn, ok, err := a.connOf(machine); ok {
		if err != nil {
			return func() (vfs.FS, error) { return nil, err }
		}
		return func() (vfs.FS, error) {
			files, err := conn.Files(a.ctx)
			if err != nil {
				return nil, err
			}
			return vfs.NewSFTP(called, conn, files.Client(), files.Close), nil
		}
	}
	return nil
}

// keepFiles keeps f, a machine's files just opened, for its file
// manager panes and its links, and returns what is kept: the files opened meanwhile,
// when something else opened them first.
func (a *app) keepFiles(machine machines.ID, f vfs.FS) vfs.FS {
	if have := a.fsFor(machine); have != nil {
		_ = f.Close()
		return have
	}
	a.machines.At(machine).Files = f
	a.fmBack(machine, f)
	a.watchFiles(machine, f)
	return f
}

// savedFolders are the folders saved for machine: a server's
// favourites, or for a machine a window reached, the ones that window
// saved for it. This computer's favourites are not where its files
// open, as its folders never were.
func (a *app) savedFolders(machine machines.ID) []string {
	if window, key, far := machine.Far(); far {
		if w := a.machines.Get(window).Window; w != nil {
			return w.Folders[key]
		}
		return nil
	}
	if machine == machines.Local {
		return nil
	}
	return a.favouritesOn(machine)
}

// setReader publishes a reader pane's state. A failure it shows for the
// first time, of a read or a save, goes to the Window Log too, where it
// stays once the pane has gone.
func (a *app) setReader(id string, r Reader) {
	was := a.st.Readers[id]
	if r.Err != "" && r.Err != was.Err {
		log.Printf("Couldn't read %s: %s", r.Path, r.Err)
	}
	if r.SaveErr != "" && r.Saves != was.Saves {
		log.Printf("Couldn't save %s: %s", r.Path, r.SaveErr)
	}
	m := make(map[string]Reader, len(a.st.Readers)+1)
	maps.Copy(m, a.st.Readers)
	m[id] = r
	a.st.Readers = m
}

// saveLines writes what a reader shows to a file on this machine.
func (a *app) saveLines(in SaveLines) {
	at, err := conf.ExpandHome(in.Path)
	if err == nil {
		err = createNew(at, func(w io.Writer) error {
			_, err := io.WriteString(w, strings.Join(in.Lines, "\n")+"\n")
			return err
		})
	}
	taken := errors.Is(err, fs.ErrExist)
	if taken {
		// Why first: a narrow pane cuts the end off.
		err = fmt.Errorf("already there, give it another name: %s", at)
	}
	r, ok := a.st.Readers[in.Pane]
	if !ok {
		// The pane closed while its save was out; a notice says how
		// it went instead.
		if err != nil {
			a.failed("Couldn't save", err.Error())
		}
		return
	}
	r.Saves++
	r.SaveErr = ""
	if err != nil {
		r.SaveErr = err.Error()
	}
	if taken {
		// Offered next time, so saving again is saving somewhere new.
		r.SaveAs = freeName(in.Path)
	}
	a.setReader(in.Pane, r)
}

// createNew writes a file that is not there yet, readable by the user
// alone. A file already there is left alone, and the error is one
// errors.Is finds fs.ErrExist in: a name that comes filled in is one
// Enter from losing that file. The file is on the disk before it
// returns, and one that could not be written whole is taken away.
func createNew(at string, write func(io.Writer) error) error {
	f, err := os.OpenFile(at, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err := write(f); err != nil {
		return errors.Join(err, f.Close(), os.Remove(at))
	}
	if err := f.Sync(); err != nil {
		return errors.Join(err, f.Close(), os.Remove(at))
	}
	if err := f.Close(); err != nil {
		return errors.Join(err, os.Remove(at))
	}
	return nil
}

// freeName is a name like typed, "~/notes.txt", that nothing has yet:
// "~/notes 2.txt", then 3 and on. It is typed back when none is found.
func freeName(typed string) string {
	ext := filepath.Ext(typed)
	stem := strings.TrimSuffix(typed, ext)
	for n := 2; n < 1000; n++ {
		try := fmt.Sprintf("%s %d%s", stem, n, ext)
		at, err := conf.ExpandHome(try)
		if err != nil {
			return typed
		}
		if _, err := os.Lstat(at); errors.Is(err, fs.ErrNotExist) {
			return try
		}
	}
	return typed
}

// showScrollback opens what a terminal pane has kept in a reader
// beside it, at the end, with the find bar open.
func (a *app) showScrollback(pane string) error {
	// A log's pane reads the log as a terminal does, and is searched
	// the same way.
	t := a.terminal(pane)
	if sh := a.shells.Get(pane); t == nil && sh != nil && a.kindOfPane(pane) == KindLog {
		t = sh.T
	}
	if t == nil {
		return errors.New("the pane in front is not a terminal or a log, so it has no scrollback")
	}
	// One viewer per pane: a second would show the same
	// text, and the first is where the user left it. Its find opens
	// again, as the command asked for a search.
	for id, r := range a.st.Readers {
		if r.Of == pane && slices.ContainsFunc(a.st.Panes, func(p Pane) bool { return p.ID == id }) {
			r.FindAgain++
			a.setReader(id, r)
			a.bringHere(id)
			return nil
		}
	}
	lines := scrollbackText(t)
	a.next++
	id := "p" + itoa(a.next)
	title := "Scrollback of " + a.titleOf(pane)
	a.addPane(a.paneOn(a.filesKey(pane), Pane{ID: id, Title: title, Kind: KindReader}), nil, Placement{Beside: pane})
	m := maps.Clone(a.st.Readers)
	if m == nil {
		m = map[string]Reader{}
	}
	// Saved on this machine, where the user is looking, under a name
	// every filesystem takes.
	m[id] = Reader{Path: title, Lines: lines, Seq: 1, Line: max(1, len(lines)), Find: true,
		Of: pane, SaveAs: filepath.Join("~", files.SafeName(a.titleOf(pane)+" scrollback")+".txt")}
	a.st.Readers = m
	return nil
}

// scrollbackText is a terminal's screen and what has scrolled off it,
// as lines of plain text.
func scrollbackText(t *uiterm.Terminal) []string {
	return strings.Split(strings.TrimRight(t.AllText(), "\n "), "\n")
}

// filesOwnStream opens the files of the kakel window w over a connection of
// their own, which open makes; closing the files closes it.
func filesOwnStream(called string, w *machines.Window, open func(ctx context.Context) (*serve.Window, error)) (vfs.FS, error) {
	win, err := open(context.Background())
	if err != nil {
		return nil, err
	}
	files, err := win.Files()
	if err != nil {
		return nil, errors.Join(err, win.Close())
	}
	client, err := sftp.NewClientPipe(files, files)
	if err != nil {
		return nil, errors.Join(err, files.Close(), win.Close())
	}
	return vfs.NewSFTP(called, w, client, func() error {
		err := errors.Join(client.Close(), files.Close())
		// The connection is the files' alone: closing it after them only
		// hears that the other end has gone too.
		_ = win.Close()
		return err
	}), nil
}
