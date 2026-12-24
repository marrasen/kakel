package app

import (
	"context"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/gunim/driver"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// The recovery sheet and the backup file (review/network-from-nothing-plan.md,
// "Your way back in" and "Everything is lost"), in the app. The sheet is shown
// whenever there is a new recovery code, and again when what it says is old and
// its user types the one on paper: kakel doesn't keep the code. The backup file
// is this computer's copy of the network, which only the code opens.

// The intents of the sheet and the backup file, from Settings › Network. One
// that saves a file asks where in the system's dialog, over the window Window,
// unless Path says it.
type (
	// NetworkSheetSave saves the sheet shown as a file.
	NetworkSheetSave struct {
		Window int
		Path   string
	}
	// NetworkSheetAgain shows a new sheet with the code of the one on paper,
	// typed or pasted as Sheet, and NetworkSheetLater puts it away: the one
	// on paper stays old.
	NetworkSheetAgain struct{ Sheet string }
	NetworkSheetLater struct{}
	// NetworkBackup saves a backup file.
	NetworkBackup struct {
		Window int
		Path   string
	}
)

// NetSheet is a recovery sheet to put on paper.
type NetSheet struct {
	// Lines are what it says, the code last, and Text all of it, to print or
	// write down.
	Lines []network.SheetLine
	Text  string
	// Opens says what it is for.
	Opens string
	// First says that the network is new, so there is no older sheet. Again
	// says that the code is the one on paper already, and the rest is new.
	First, Again bool
	// Old is the kakel that was the hub, with its device ID, "" for a hub
	// that was no kakel's. Phones names the phones that need new codes.
	Old, OldDevice, Phones string
	// Elsewhere says what to do as the hub, taken over here, is in another
	// place than the one its name leads to.
	Elsewhere string
}

// NetSheetAge is how the recovery sheet on paper stands, and the backup file.
type NetSheetAge struct {
	// Old says what isn't so any more, or what kakel doesn't know of it, ""
	// while there is nothing to do about it. Right says that the sheet is as the
	// network is: without either, that isn't known yet.
	Old   string
	Right bool
	// Backup says how old the last backup file is, and BackupOld that it is
	// no use with the sheet on paper now, or that there is none.
	Backup    string
	BackupOld bool
}

// newSheet is what the page of a new recovery sheet says besides.
type newSheet struct {
	old, oldDevice, phones, elsewhere string
	first, again                      bool
	// facts are what the sheet says of a network whose copy this kakel lost as
	// it was made.
	facts network.SheetFacts
}

// handleNetSheet carries out an intent of the sheet or the backup file, and
// reports whether it was one.
func (a *app) handleNetSheet(in any) bool {
	switch in := in.(type) {
	case NetworkSheetSave:
		a.sheetSave(in)
	case NetworkSheetAgain:
		a.sheetAgain(in.Sheet)
	case NetworkSheetLater:
		if s := a.net.sheet; s != nil && s.again {
			a.net.code, a.net.sheet = "", nil
		}
	case NetworkBackup:
		a.backupSave(in)
	default:
		return false
	}
	return true
}

// sheetNow is the recovery sheet to show, false while there is no code to put
// on it.
func (a *app) sheetNow() (network.Sheet, bool) {
	code, err := network.ParseRecoveryCode(a.net.code)
	if a.net.code == "" || err != nil {
		return network.Sheet{}, false
	}
	s := network.Sheet{Code: code}
	if a.net.roster != nil {
		s.SheetFacts = network.FactsOf(a.net.roster, a.net.info.Name)
	} else if a.net.sheet != nil {
		s.SheetFacts = a.net.sheet.facts
	}
	return s, true
}

// sheetState is the sheet as it is shown, nil for none.
func (a *app) sheetState() *NetSheet {
	s, ok := a.sheetNow()
	if !ok {
		return nil
	}
	out := &NetSheet{Lines: s.Lines(), Text: s.Text(), Opens: s.Opens()}
	if n := a.net.sheet; n != nil {
		out.First, out.Again, out.Old, out.OldDevice, out.Phones = n.first, n.again, n.old, n.oldDevice, n.phones
		out.Elsewhere = n.elsewhere
		if r := a.net.roster; out.OldDevice != "" && r != nil {
			if _, in := r.Device(out.OldDevice); !in {
				// Removed already: nothing to offer.
				out.OldDevice = ""
			}
		}
	}
	return out
}

// sheetKept is NetworkCodeSaved: its user has the sheet on paper. What it says
// is noted for all their laptops and desktops, so that each knows when it gets
// old, and the code is forgotten.
func (a *app) sheetKept() {
	s, ok := a.sheetNow()
	a.net.codeKept = a.net.code
	a.net.code, a.net.sheet = "", nil
	a.stepsOnPaper()
	if m := a.net.m; m != nil {
		a.netStep(func(context.Context) error { return m.ForgetNewCode() }, func(err error) {
			if err != nil {
				a.failed("Couldn't forget the recovery code kept for you", err.Error())
			}
		})
		if ok && m.Joined() {
			a.netWriteThen("note what your recovery sheet says", func(m *netmember.Member) error { return m.SheetSaved(s.SheetFacts) }, func() {
				if a.net.m == m {
					a.sheetLooked(m)
				}
			})
		}
	}
	// The offer to share this kakel's machines waits for it.
	a.netReadShared()
}

// sheetAgain shows a new sheet with the code of the old one.
func (a *app) sheetAgain(text string) {
	const form = "sheet"
	if a.net.m == nil || a.net.roster == nil || a.net.code != "" {
		return
	}
	code, err := network.FindRecoveryCode(text)
	switch {
	case err != nil:
		a.netProblem(form, errNoCodeIn)
		return
	case !a.net.roster.IsRecoveryKey(adminPub(code)):
		a.netProblem(form, errors.New("that sheet was replaced: use the newest one. Its code is another than the network's now"))
		return
	}
	a.netProblem(form, nil)
	a.net.code, a.net.sheet = code.String(), &newSheet{again: true}
}

// errNoCodeIn says that what was typed holds no recovery code.
var errNoCodeIn = errors.New("there is no recovery code in that: check it for typing mistakes, or copy the whole sheet")

// sheetGrace is how long kakel waits before it says that it doesn't know what
// the sheet says: somebody may be writing the new one down just now.
var sheetGrace = 10 * time.Minute

// sheetLooked reads how the sheet on paper stands, and says once when it got
// old.
func (a *app) sheetLooked(m *netmember.Member) {
	a.net.sheetAge = NetSheetAge{}
	if !m.Joined() || a.net.info.Role != network.RoleAdmin || a.net.roster == nil {
		return
	}
	a.net.sheetAge.Backup, a.net.sheetAge.BackupOld = backupWords(m, time.Now())
	if a.net.code != "" {
		return
	}
	age := m.Sheet()
	if age.Unknown && !a.netSynced1() {
		// What the others know of it may not be here yet.
		return
	}
	a.net.sheetAge.Old = sheetOldWords(age, len(a.net.roster.DoorKey) > 0)
	a.net.sheetAge.Right = a.net.sheetAge.Old == ""
	if !age.Unknown {
		a.net.sheetUnknown = time.Time{}
	} else if a.net.sheetUnknown.IsZero() {
		a.net.sheetUnknown = time.Now()
		time.AfterFunc(sheetGrace, func() {
			a.toLoop(func() {
				if a.net.m == m {
					a.sheetLooked(m)
					a.showNetwork()
				}
			})
		})
	}
	if a.net.sheetAge.Old == "" || a.opts.serve.on || age.Unknown && time.Since(a.net.sheetUnknown) < sheetGrace || !m.SayOldSheet() {
		return
	}
	a.notify("Make a new recovery sheet", a.net.sheetAge.Old+" Go to Settings › Network, Recovery sheet.", "")
	log.Printf("network: %s", a.net.sheetAge.Old)
}

// sheetOldWords say why the sheet on paper is to be made again, "" for a sheet
// that is as it should be. hub says that the network has a door key, as one with
// a hub does.
func sheetOldWords(age netmember.SheetAge, hub bool) string {
	if age.Unknown {
		if age.Replaced {
			return "The recovery sheet was replaced, and nobody has said yet that the new one is on paper."
		}
		if !hub {
			return "kakel doesn't know what your recovery sheet says. One from an older kakel lacks the hub's address and fingerprint, " +
				"which a new computer needs to find your network."
		}
		return "kakel doesn't know what your recovery sheet says. One from an older kakel lacks the hub's door key, " +
			"which a new computer needs to find your other computers."
	}
	if len(age.Old) == 0 {
		return ""
	}
	var what []string
	for _, f := range age.Old {
		switch f {
		case network.SheetName:
			what = append(what, "the network's name")
		case network.SheetAddress:
			if !hub {
				what = append(what, "the hub's address or fingerprint")
				continue
			}
			what = append(what, "the hub's address")
		case network.SheetPort:
			what = append(what, "the hub's UDP port")
		case network.SheetDoor:
			what = append(what, "the hub's door key")
		}
	}
	verb := " has changed."
	if len(what) > 1 {
		verb = " have changed."
	}
	return "Your recovery sheet is old: " + wordsAnd(what) + verb
}

// backupWords say how old the last backup file is, and whether it is no use
// with the sheet on paper now, or isn't there.
func backupWords(m *netmember.Member, now time.Time) (string, bool) {
	made, old, ok := m.LastBackup()
	switch {
	case !ok:
		return "This computer has saved no backup file yet.", true
	case old:
		return "The last backup file was saved " + backupAge(made.At, now) + ", before you got a new recovery sheet. It opens only with the old sheet: save a new one.", true
	}
	return "The last backup file was saved " + backupAge(made.At, now) + ". What came later isn't in it.", false
}

// backupAge is when at was, with how long ago that is.
func backupAge(at, now time.Time) string {
	d := now.Sub(at)
	when := hubWhen(at, now)
	switch days := int(d.Hours() / 24); {
	case days >= 60:
		return strings.TrimSpace(when) + ", " + strconv.Itoa(days/30) + " months ago"
	case days >= 2:
		return strings.TrimSpace(when) + ", " + strconv.Itoa(days) + " days ago"
	case days == 1:
		return strings.TrimSpace(when) + ", a day ago"
	case d >= time.Minute:
		return "today" + when
	}
	return "just now"
}

// fileName is name as a part of a file's name.
func fileName(name string) string {
	s := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || r < ' ' {
			return '-'
		}
		return r
	}, strings.TrimSpace(name))
	return strings.Trim(s, ". ")
}

// saveWhere asks where to save a file called name, for a window of its own
// goroutine, and gives the path to then on the program's. Where the system has
// no dialog it is the user's home folder, under a name that nothing has, and
// home says so.
func (a *app) saveWhere(window int, title, what, name string, kinds driver.FileFilter, then func(path string, home bool)) {
	w := a.winByID(window)
	if w == nil || w.gone {
		a.failed(what, "The window is closed.")
		return
	}
	c := w.c
	go func() {
		path, err := c.SaveFile(a.ctx, driver.SaveOptions{Title: title, Name: name, Filters: []driver.FileFilter{kinds}})
		home := noDialog(err)
		if home {
			log.Printf("network: no dialog to save a file in, so it goes in the home folder: %v", err)
			path, err = freeInHome(name)
		}
		a.toLoop(func() {
			switch {
			case err != nil && !errors.Is(err, context.Canceled):
				a.failed(what, reason(err))
			case err == nil && path != "":
				then(path, home)
			}
			a.showNetwork()
		})
	}()
}

// savedWhere says where a sheet or backup was saved, at path. Saved in the
// home folder, as with no dialog to ask, it says to move it: this computer
// is the one it is to save the network from.
func savedWhere(path string, home bool) string {
	if home {
		return "Move it to a USB stick or another computer now: it is there for when this one is lost. " +
			"No dialog could open to ask where, so it is in your home folder: " + path + "."
	}
	return "It is in " + path + "."
}

// keepAway is what a backup's notice says after where it is, unless that
// said it already.
func keepAway(home bool) string {
	if home {
		return ""
	}
	return " Keep it away from this computer."
}

// noDialog reports whether err says that the system showed no file dialog:
// anything but that kakel closes. One with no portal, or no session bus, has
// none, and each says so in its own way.
func noDialog(err error) bool { return err != nil && !errors.Is(err, context.Canceled) }

// freeInHome is a path for name in the user's home folder that nothing has.
func freeInHome(name string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; ; i++ {
		p := filepath.Join(home, name)
		if i > 1 {
			p = filepath.Join(home, base+" "+strconv.Itoa(i)+ext)
		}
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return p, nil
		} else if err != nil {
			return "", err
		}
	}
}

// Kinds of file for the dialogs.
var (
	sheetKind  = driver.FileFilter{Name: "Recovery sheet", Patterns: []string{"*.txt"}}
	backupKind = driver.FileFilter{Name: "kakel backup", Patterns: []string{"*" + backupExt}}
	bothKinds  = driver.FileFilter{Name: "Recovery sheet or backup file", Patterns: []string{"*.txt", "*" + backupExt}}
	anyKind    = driver.FileFilter{Name: "All files", Patterns: []string{"*"}}
)

// backupExt ends a backup file's name.
const backupExt = ".kakelbackup"

// sheetSave saves the sheet shown as a file, to print.
func (a *app) sheetSave(in NetworkSheetSave) {
	const what = "Couldn't save the recovery sheet"
	s, ok := a.sheetNow()
	if !ok {
		return
	}
	save := func(path string, home bool) {
		// Off the program's goroutine: a slow USB stick takes its time.
		go func() {
			err := saveWhole(path, []byte(s.Text()))
			a.toLoop(func() {
				if err != nil {
					a.failed(what, reason(err))
				} else {
					a.worked("Recovery sheet saved", savedWhere(path, home)+" Print it, and delete the file: whoever has it can take over your network.", "")
				}
				a.showNetwork()
			})
		}()
	}
	if in.Path != "" {
		save(in.Path, false)
		return
	}
	a.saveWhere(in.Window, "Save the recovery sheet", what, fileName("kakel recovery sheet "+hubNetName(s.Name))+".txt", sheetKind, save)
}

// backupSave saves a backup file.
func (a *app) backupSave(in NetworkBackup) {
	const what = "Couldn't save the backup"
	m := a.net.m
	if m == nil || !m.Joined() || a.net.busy != "" {
		return
	}
	save := func(path string, home bool) {
		if a.net.m != m {
			return
		}
		a.netStep(func(context.Context) error {
			b, err := m.Backup()
			if err != nil {
				return err
			}
			if err := saveWhole(path, b); err != nil {
				return err
			}
			return m.BackupSaved()
		}, func(err error) {
			if err != nil {
				a.failed(what, reason(err))
				return
			}
			a.worked("Backup saved", savedWhere(path, home)+keepAway(home)+" Only your recovery sheet opens it.", "")
			if a.net.m == m {
				a.sheetLooked(m)
			}
		})
	}
	if in.Path != "" {
		save(in.Path, false)
		return
	}
	a.saveWhere(in.Window, "Save a backup", what,
		fileName("kakel backup "+hubNetName(a.net.info.Name)+" "+time.Now().Format(time.DateOnly))+backupExt, backupKind, save)
}

// readMost reads the file at path, which may hold most bytes.
func readMost(path string, most int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, most+1))
	if err == nil && int64(len(b)) > most {
		err = errors.New("the file is too big")
	}
	return slices.Clip(b), err
}

// saveWhole writes b as the file at path, readable by its user alone, so that
// a file there before stays whole when it can't.
func saveWhole(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".kakel-*")
	if err != nil {
		// A folder that takes no other file than the one the user chose.
		return os.WriteFile(path, b, 0o600)
	}
	tmp := f.Name()
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}
