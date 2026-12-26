package app

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/marrasen/gunim/driver"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/secrets"
)

// Recover a network (review/network-from-nothing-plan.md, "Everything is lost"), in
// the app: a computer that is in no network takes one back with the recovery
// sheet. It asks the hubs that still run where the sheet says. It starts a hub
// of its own too, with the sheet's port and door key, and the computers that
// are left come to it and hand it their copies, as one may know a newer list
// than any hub. A backup file gives one too. Then its user is shown the whole network, says who stays, and
// the sheet signs that. The rules are kept in netmember (Rescue): here is what
// the user sees of them.

// The intents of Recover a network, from Settings › Network.
type (
	// NetworkRecover starts with Code, the recovery sheet as typed or pasted,
	// whole or its code alone, and with the backup file opened before, if one
	// was. Host, Port and Door are typed for a sheet that doesn't say them.
	// Relay with Fingerprint is a relay or hub that still runs, for a sheet
	// from an older kakel.
	// Passphrase is the one of the secrets, where this computer has none
	// yet: they are made with it before anything else.
	NetworkRecover struct {
		Code, Host, Port, Door string
		Relay, Fingerprint     string
		Passphrase             string
	}
	// NetworkRecoverOpen asks for a file in the system's dialog, over the
	// window Window, unless Path names it: the recovery sheet, or a backup.
	NetworkRecoverOpen struct {
		Window int
		Path   string
	}
	// NetworkRecoverNoFile forgets the backup file opened.
	NetworkRecoverNoFile struct{}
	// NetworkRecoverGo goes on with what came: it lists the network, and signs
	// once its user says who stays.
	NetworkRecoverGo struct{}
	// NetworkRecoverStop gives it up. What was typed is in the form again.
	NetworkRecoverStop struct{}
)

// NetRecover is Recover a network, as Settings › Network shows it.
type NetRecover struct {
	// Fill is what to fill the form with: a sheet read from a file, or what was
	// typed before Cancel. Fills counts them, so the same file twice fills it
	// twice. File names the backup file opened, "" for none.
	Fill  NetworkRecover
	Fills uint64
	File  string
	// NoDialog says that the system has no dialog to choose a file in, so its
	// path is typed.
	NoDialog bool
	// Stops says that what is under way ends with NetworkRecoverStop.
	Stops bool
	// On says that it waits for copies, and the rest is how that stands.
	On bool
	// Name is what the network is called, as far as it is known.
	Name string
	// Through is the hub or relay that still runs, "" when this computer
	// becomes the hub: at Port, and at home at At. Problem says why its hub
	// doesn't run, Firewall what may keep the others out. Door is the door key
	// as its user typed it, in the sheet's letters, "" when they typed none: the
	// computers that are left find this one by that and Port.
	Through  string
	Port     int
	Door     string
	At       string
	Problem  string
	Firewall []string
	// From are those that gave a copy, and Kakels how many of them are
	// computers. Ready says that there is enough to go on.
	From   []NetRecoverFrom
	Kakels int
	Ready  bool
	// Alone says that the network had only a relay, so no computer that is left
	// looks for this one.
	Alone bool
	// Warn says what else was heard, "" for nothing: that the sheet may be an
	// old one, or that a copy couldn't be taken.
	Warn string
	// Pass says that the form asks for the passphrase of the secrets, as this
	// computer has none, and Locked that this page made them already.
	Pass, Locked bool
}

// NetRecoverFrom is one who gave a copy of the network: Says it in a sentence,
// and Done once all of it is here. ID tells them apart.
type NetRecoverFrom struct {
	ID, Says string
	Done     bool
}

// recoverHere is Recover a network under way.
type recoverHere struct {
	// typed is what was typed or opened, and fills, file and fileName are what
	// was opened before it starts.
	typed    NetworkRecover
	fills    uint64
	file     []byte
	fileName string
	// noDialog says that the system has no dialog to choose a file in.
	noDialog bool
	// locked says that the form made the secrets.
	locked bool
	// r is the recovery, nil before it starts, with sheet, and stop ends what
	// looks for hubs meanwhile. waits says the page of it is shown. paper is what
	// its user typed of the sheet, and sheet has what a copy says besides.
	r     *netmember.Rescue
	paper network.Sheet
	sheet network.Sheet
	stop  context.CancelFunc
	waits bool
	// cancel ends what is under way, where Cancel does: a look for the network, or
	// for who is in it. Nil for nothing such.
	cancel context.CancelFunc
	// gone are the hubs and relays that gave the network, and that its user said
	// are gone for good. next says to go on to the list once the hub here runs in
	// the place of one.
	gone []network.Relay
	next bool
	// list is the list of who stays, while it is shown.
	list *recoverListed
	// folder says that the folder of this computer's hub is made, and again
	// that the hub is tried again in a moment.
	folder, again bool
	// state is how far it is, as last told.
	state netmember.RescueState
	// item is the vault's item of the admin key made for it, and admin the
	// key, kept for another try once it was signed, while it isn't known whether
	// the hub took it, or this computer couldn't keep the network.
	item  string
	admin ed25519.PrivateKey
	// vault is the vault key made for it, and vaultItem the vault's item of it.
	vault     *ecdh.PublicKey
	vaultItem string
}

// recoverListed is the list of who stays that the question id shows.
type recoverListed struct {
	id   uint64
	look netmember.SheetLook
	as   recoverAs
}

// Waits of a recovery. Tests shorten them.
var (
	// recoverLookAgain is how often a hub that still runs is looked for again,
	// while nobody came.
	recoverLookAgain = 30 * time.Second
	// recoverHubAgain is how often this computer's hub is tried again when its
	// port is taken.
	recoverHubAgain = 10 * time.Second
	// recoverAskAgain is how often a hub that may have taken what was signed is
	// asked again, after kakel stopped in between.
	recoverAskAgain = 15 * time.Second
)

const recoverForm = "recover"

// handleRecover carries out an intent of Recover a network, and reports whether it
// was one.
func (a *app) handleRecover(in any) bool {
	switch in := in.(type) {
	case NetworkRecover:
		a.networkRecover(in)
	case NetworkRecoverOpen:
		a.recoverOpen(in)
	case NetworkRecoverNoFile:
		a.net.recover.file, a.net.recover.fileName = nil, ""
	case NetworkRecoverGo:
		a.recoverGo()
	case NetworkRecoverStop:
		a.recoverStop()
	default:
		return false
	}
	return true
}

// adminPub is the public key that code signs with.
func adminPub(code network.RecoveryCode) ed25519.PublicKey {
	return code.AdminKey().Public().(ed25519.PublicKey)
}

// homeLine is where a sheet says where home is, newest and older ones.
var homeLine = regexp.MustCompile(`(?i)\b(?:hub address|your home):`)

// readSheet is network.ReadSheet, for a sheet that its user types: the home's name
// may have letters as å, ä and ö, as the Address step takes it.
func readSheet(text string) (s network.Sheet, bad []string, err error) {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		at := homeLine.FindAllStringIndex(line, -1)
		if len(at) == 0 {
			continue
		}
		from := at[len(at)-1][1]
		lines[i] = line[:from] + homeWord.ReplaceAllStringFunc(line[from:], func(w string) string {
			if !strings.Contains(w, ".") || !strings.ContainsFunc(w, func(r rune) bool { return r > unicode.MaxASCII }) {
				return w
			}
			return asHost(w)
		})
	}
	return network.ReadSheet(strings.Join(lines, "\n"))
}

// homeWord is a word of homeLine.
var homeWord = regexp.MustCompile(`[^\s,;]+`)

// recoverSheet is what is typed, as a sheet.
func recoverSheet(in NetworkRecover) (network.Sheet, error) {
	s, bad, err := readSheet(in.Code)
	if err != nil {
		return s, errNoCodeIn
	}
	if h := strings.TrimSpace(in.Host); h != "" {
		// As one copies it, with the port behind it.
		if only, port, err := net.SplitHostPort(h); err == nil {
			h = only
			if strings.TrimSpace(in.Port) == "" {
				in.Port = port
			}
		}
		h = asHost(h)
		if err := network.CheckHubHost(h); err != nil {
			return s, err
		}
		s.Hosts = []string{h}
	}
	if p := strings.TrimSpace(in.Port); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return s, errors.New("the UDP port is a number from 1 to 65535: look on the sheet")
		}
		s.Port = n
		bad = slices.DeleteFunc(bad, func(l string) bool { return l == "UDP port" })
	}
	if d := strings.TrimSpace(in.Door); d != "" {
		if s.Door, err = network.ParseDoorKey(d); err != nil {
			return s, errors.New("that is not a door key: it is 16 letters and digits in groups of four. Check it for typing mistakes")
		}
		bad = slices.DeleteFunc(bad, func(l string) bool { return l == "Door key" })
	}
	if len(bad) > 0 {
		return s, fmt.Errorf("the sheet's line “%s” can't be read: check it for typing mistakes", bad[0])
	}
	return s, nil
}

// networkRecover starts a recovery: it looks for copies of the network, and
// nothing changes yet.
func (a *app) networkRecover(in NetworkRecover) {
	if a.whenOut(func() { a.networkRecover(in) }) {
		return
	}
	re := &a.net.recover
	if re.r != nil || a.net.busy != "" {
		return
	}
	if a.netUnread("Couldn't recover a network") {
		return
	}
	if a.net.m != nil {
		a.netProblem(recoverForm, netmember.ErrInNetwork)
		return
	}
	sheet, err := recoverSheet(in)
	if err != nil {
		a.netProblem(recoverForm, err)
		return
	}
	var typed network.Relay
	if strings.TrimSpace(in.Relay) != "" || strings.TrimSpace(in.Fingerprint) != "" {
		if typed, err = relayFrom(in.Relay, in.Fingerprint); err != nil {
			a.netProblem(recoverForm, err)
			return
		}
	} else if sheet.Relay != "" && sheet.Port == 0 {
		if typed, err = relayFrom(sheet.Relay, sheet.Print); err != nil {
			a.netProblem(recoverForm, fmt.Errorf("the hub on the sheet can't be read: %w", err))
			return
		}
	}
	root, err := a.networkRoot()
	if err != nil {
		a.netProblem(recoverForm, err)
		return
	}
	pass := in.Passphrase
	v, err := a.vault()
	if err != nil {
		a.netProblem(recoverForm, err)
		return
	}
	if !v.Exists() && pass == "" {
		a.netProblem(recoverForm, errors.New("type a passphrase for your secrets first: this computer has none yet, and they keep the network's new key"))
		return
	}
	a.netProblem(recoverForm, nil)
	in.Passphrase = ""
	re.typed = in
	if v.Exists() {
		// Secrets that are there are unlocked where the keys go in, as the
		// network is signed (recoverWithKey).
		a.recoverLook(in, sheet, typed, root)
		return
	}
	// None yet: they are made first, with the passphrase typed on the form.
	// They keep the keys made for the network. Nothing else changes before.
	a.createSecrets(secretsFor{what: "Couldn't recover the network",
		stayed: "your secrets stayed locked, so nothing was looked for. Choose Next to try again",
		made:   func() { re.locked = true }}, pass,
		func(err error) {
			a.net.busy = ""
			a.netProblem(recoverForm, err)
		}, func(*secrets.Vault) error {
			a.net.busy = ""
			if re.r != nil || a.net.m != nil {
				return nil
			}
			a.recoverLook(in, sheet, typed, root)
			return nil
		})
}

// recoverLook looks for the network that sheet is of, once the secrets are open:
// at the relay typed, if any, and in the backup file opened.
func (a *app) recoverLook(in NetworkRecover, sheet network.Sheet, typed network.Relay, root string) {
	re := &a.net.recover
	file, paper := re.file, sheet
	a.net.busy = "Looking for your network…"
	ctx, stop := context.WithCancel(a.ctx)
	re.cancel = stop
	stand := netmember.RescueNone
	var r *netmember.Rescue
	var state netmember.RescueState
	port, hubErr := 0, error(nil)
	a.netStep(func(context.Context) (err error) {
		defer func() {
			if err != nil && r != nil {
				r.Stop()
			}
		}()
		if r, err = netmember.NewRescue(root, deviceName(), sheet.Code, func() { a.recoverHeard(ctx) }); err != nil {
			if errors.Is(err, netmember.ErrRescueKept) {
				stand = netmember.HowRescue(root)
			}
			return err
		}
		if file != nil {
			if err := r.TakeFile(file); err != nil {
				return fmt.Errorf("the backup file: %w", err)
			}
			sheet = sheetFrom(sheet, r)
		}
		if typed.Address != "" {
			if err := r.TakeRelay(ctx, typed, sheet.Door); err != nil && (file == nil || errors.Is(err, netmember.ErrSheetReplaced)) {
				return fmt.Errorf("the network couldn't be read from %s: %w", typed.Address, err)
			} else if err != nil {
				log.Printf("network: recover: %s gave no copy, and the backup file did: %v", typed.Address, err)
			}
		} else if _, err := r.TakeHub(ctx, sheet.SheetFacts); err != nil {
			// The sheet was replaced, and a hub's list proves it.
			return err
		}
		if err := ctx.Err(); err != nil {
			// Cancelled: nothing more is made.
			return err
		}
		state = r.State()
		if !state.Found && (sheet.Port == 0 || len(sheet.Door) == 0) {
			return errors.New("the code alone isn't enough to find your other computers. Type the UDP port and the door key that the sheet says too, or open a backup file")
		}
		if wantsHub(state, sheet) {
			port, hubErr = a.recoverFolder(sheet)
		}
		return nil
	}, func(err error) {
		re.cancel = nil
		if ctx.Err() != nil {
			a.recoverLookStopped(r, err == nil)
			return
		}
		if err != nil || a.net.m != nil {
			stop()
			if err == nil {
				// In a network by another way meanwhile.
				go r.Stop()
			}
			if errors.Is(err, netmember.ErrRescueKept) {
				a.net.busy = ""
				a.recoverKeptAsk(in, stand)
				return
			}
			a.netProblem(recoverForm, err)
			return
		}
		a.net.busy = ""
		re.r, re.paper, re.sheet, re.stop, re.state, re.waits = r, paper, sheet, stop, state, true
		if at := throughWords(state); at != "" {
			log.Printf("network: recover: %s still runs, and gave the network", at)
		}
		if port != 0 || hubErr != nil {
			a.recoverHubMade(port, hubErr)
		}
		go a.recoverLooks(ctx, r, recoverLookAgain)
	})
}

// recoverLookStopped follows a look for the network that its user cancelled. The
// form has what was typed still. made says that it was done by then, so that r
// and a hub's folder are there.
func (a *app) recoverLookStopped(r *netmember.Rescue, made bool) {
	done := func() {
		a.net.busy = ""
		a.netProblem(recoverForm, nil)
		log.Printf("network: recover: cancelled while it looked for the network, and nothing changed")
	}
	if !made {
		done()
		return
	}
	a.net.busy = "Stopping…"
	a.netStep(func(context.Context) error {
		r.Stop()
		return nil
	}, func(error) {
		done()
		a.recoverHubGone(nil)
	})
}

// wantsHub reports whether this computer starts a hub for a recovery that
// stands as st says: where no other lives, and beside one that does too, when
// the computers that are left can find it. One of them may know a newer list
// than the hub that answers.
func wantsHub(st netmember.RescueState, s network.Sheet) bool {
	return len(st.Through.Pin) == 0 || s.Port != 0 && len(s.Door) > 0
}

// recoverKeptAsk asks what to do with a recovery signed here before, which
// stands, or may, as stand says, as in starts another.
func (a *app) recoverKeptAsk(in NetworkRecover, stand netmember.RescueStand) {
	text := "You recovered a network on this computer before, and it isn't known yet whether your hub took it. kakel asks the hub again by itself.\n\n" +
		"If the hub did take it, the sheet you have is used up, and the new recovery sheet is only here. Give it up, and nobody has that sheet any more. " +
		"Wait, if the hub may still come back."
	if stand == netmember.RescueTaken {
		text = "You recovered a network on this computer before, and that worked. Only its folder couldn't be put in its place yet. kakel tries that again by itself.\n\n" +
			"The sheet you have is used up, and the new recovery sheet is only here. Give it up, and nobody has that sheet any more. " +
			"To keep it, see that the disk has room, and that no other program has kakel's folder open. Then wait a moment."
	}
	if a.net.keptStuck {
		again := "Choose Try again in Settings › Network first. If it works, nothing is lost. "
		if a.net.keptKeyring {
			again = "Unlock the system keyring, or sign out and in again, and choose Try again in Settings › Network. Then nothing is lost. "
		}
		used := "If your hub took the recovery, the sheet you have is used up, and"
		if stand == netmember.RescueTaken {
			used = "The sheet you have is used up, and"
		}
		text = "You recovered a network on this computer before, and kakel can't go on with that now. " + a.net.kept + "\n\n" +
			again + "If that never works, choose Set aside… there, which keeps the folder.\n\n" +
			used + " the new recovery sheet is only here. Give it up, and nobody has that sheet any more."
	}
	id := uint64(0)
	id = a.askStays(Ask{Title: "Give up the recovery that was signed?", Yes: "Give it up", Danger: true, Text: text}, func(ans AskAnswered) {
		if ans.Ticking {
			return
		}
		a.dropAsk(id)
		if !ans.Yes || a.net.m != nil || a.net.recover.r != nil || a.net.busy != "" {
			return
		}
		root, err := a.networkRoot()
		if err != nil {
			a.netProblem(recoverForm, err)
			return
		}
		a.net.busy = "Giving up the old recovery…"
		var items []string
		a.netStep(func(context.Context) (err error) {
			items, err = netmember.DropRescue(root)
			return err
		}, func(err error) {
			a.net.busy = ""
			if err != nil {
				a.netProblem(recoverForm, fmt.Errorf("the old recovery couldn't be given up: %w", err))
				return
			}
			log.Printf("network: recover: the recovery signed before is given up by its user")
			a.netKeeps(nil)
			a.recoverDropKey(items...)
			a.recoverHubGone(func() { a.networkRecover(in) })
		})
	})
}

// recoverDropKey takes the keys made for a recovery, the vault's items ids,
// out of the vault again, off the program's goroutine.
func (a *app) recoverDropKey(ids ...string) {
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == "" })
	if len(ids) == 0 {
		return
	}
	v, err := a.vaultOpen()
	if err != nil {
		log.Printf("network: recover: the keys made for it stay in your secrets: %v", err)
		return
	}
	go func() {
		for _, id := range ids {
			if err := v.Remove(id); err != nil && !errors.Is(err, secrets.ErrNoSuchItem) {
				log.Printf("network: recover: a key made for it stays in your secrets: %v", err)
			}
		}
		a.toLoop(a.showVault)
	}()
}

// sheetFrom puts what r's copy says of the hub where the sheet says nothing.
func sheetFrom(s network.Sheet, r *netmember.Rescue) network.Sheet {
	m := r.Member()
	if m == nil {
		return s
	}
	now, err := m.Roster()
	if err != nil {
		return s
	}
	if len(s.Door) == 0 {
		s.Door = slices.Clone(now.DoorKey)
	}
	if old, ok := r.Old(s.SheetFacts); ok {
		if s.Port == 0 {
			s.Port = old.Hub.Port
		}
		if len(s.Hosts) == 0 {
			s.Hosts = slices.Clone(old.Hub.Hosts)
		}
	}
	return s
}

// throughWords is the hub or relay that still runs, for a person, "" for none.
func throughWords(st netmember.RescueState) string {
	switch {
	case len(st.Through.Pin) == 0:
		return ""
	case st.Through.Hub == nil:
		return "the hub at " + st.At
	}
	if host, _, err := net.SplitHostPort(st.At); err == nil {
		return "the hub at " + host
	}
	return "the hub at " + st.At
}

// recoverHeard shows what r heard. It runs on a goroutine of r's.
func (a *app) recoverHeard(ctx context.Context) {
	a.toLoop(func() {
		r := a.net.recover.r
		if r == nil || ctx.Err() != nil {
			return
		}
		go func() {
			// It may wait for a step that asks a hub.
			st, names := r.State(), rescueNames(r)
			a.toLoop(func() {
				if a.net.recover.r == r {
					a.recoverNamed(names)
					a.recoverStands(st)
					a.showNetwork()
				}
			})
		}()
	})
}

// rescueNames are what r's copies call the computers and phones, by their ID.
func rescueNames(r *netmember.Rescue) map[string]string {
	m := r.Member()
	if m == nil {
		return nil
	}
	names := m.Names()
	for id, b := range m.Phones() {
		if names[id] == "" && b.Name != "" {
			names[id] = b.Name
		}
	}
	return names
}

// recoverNamed keeps names for the list of who stays, as those that it names are gone
// from here. A list that is shown already, as a copy stopped halfway, or another came
// after it, has them too then. What its user ticked stays.
func (a *app) recoverNamed(names map[string]string) {
	if a.net.gone == nil {
		a.net.gone = map[string]string{}
	}
	isNew := false
	for id, n := range names {
		isNew = isNew || a.net.gone[id] != n
		a.net.gone[id] = n
	}
	l := a.net.recover.list
	if l == nil || !isNew {
		return
	}
	a.askChanges(l.id, func(q *Ask) {
		rows := a.recoverRows(l.look, l.as, netmember.Now())
		for i := range rows {
			if at := slices.IndexFunc(q.Later.Rows, func(r AskRow) bool { return r.ID == rows[i].ID }); at >= 0 {
				rows[i].Ticked = q.Later.Rows[at].Ticked
			}
		}
		// What this computer's row says of the synced secrets hangs on the ticks.
		var ticked []string
		for _, r := range rows {
			if r.Ticked {
				ticked = append(ticked, r.ID)
			}
		}
		look := l.look
		look.Rows = slices.Clone(look.Rows)
		sheetTicks(&look, ticked)
		q.Later.Rows = a.secretsNoted(rows, look, "")
	})
}

// recoverStands takes how far the recovery is. A newer list may have the hub
// that still runs be none any more: then this computer takes its place.
func (a *app) recoverStands(st netmember.RescueState) {
	re := &a.net.recover
	was := throughWords(re.state)
	re.state = st
	switch now := throughWords(st); {
	case now == was:
	case now != "":
		log.Printf("network: recover: %s answers, and gave the network", now)
	default:
		log.Printf("network: recover: %s is no hub of the network any more, as a newer list says", was)
	}
	if a.hub.srv != nil || re.again || a.net.busy != "" || !wantsHub(st, re.sheet) {
		return
	}
	if re.folder {
		a.recoverHub()
		return
	}
	if a.hub.problem != "" {
		// Its folder couldn't be made, and that is said.
		return
	}
	r, sheet, port := re.r, re.sheet, 0
	a.netStep(func(context.Context) (err error) {
		port, err = a.recoverFolder(sheet)
		return err
	}, func(err error) {
		if a.net.recover.r == r && a.hub.srv == nil {
			a.recoverHubMade(port, err)
		}
	})
}

// recoverHubMade goes on once the hub's folder is made, for port, or couldn't
// be, as err says.
func (a *app) recoverHubMade(port int, err error) {
	re := &a.net.recover
	a.hub.kept, a.hub.keptRead, a.hub.plan, a.hub.planPort, a.hub.port = hubKept{}, false, nil, 0, port
	if err != nil {
		re.next = false
		a.hub.problem = capital(err.Error())
		log.Printf("network: recover: %v", err)
		return
	}
	re.folder = true
	a.recoverHub()
	a.recoverNext()
}

// recoverNext goes on to the list, once the hub here runs in the place of one
// that its user said is gone. When it can't, the page says why.
func (a *app) recoverNext() {
	re := &a.net.recover
	if !re.next || a.net.busy != "" {
		return
	}
	if re.next = false; a.hub.srv != nil {
		a.recoverGo()
	}
}

// recoverHub starts the hub that the computers that are left come to, in the
// old one's place. While its port is taken, it is tried again, unless another
// hub still runs: that may be on this computer too.
func (a *app) recoverHub() {
	re := &a.net.recover
	if err := a.hubOpen(); err == nil {
		log.Printf("network: recover: a hub in the old one's place waits for the computers that are left, on UDP port %d", a.hub.port)
		return
	}
	if throughWords(re.state) != "" {
		return
	}
	r := re.r
	re.again = true
	time.AfterFunc(recoverHubAgain, func() {
		a.toLoop(func() {
			if re := &a.net.recover; re.r == r {
				re.again = false
				if a.hub.srv == nil {
					a.recoverHub()
					a.showNetwork()
				}
			}
		})
	})
}

// recoverFolder makes the hub's folder for a recovery: the old hub's port and
// door key, which the others know. What was there before is set aside. It
// returns the port, and runs off the program's goroutine.
func (a *app) recoverFolder(s network.Sheet) (int, error) {
	dir, err := a.hubDir()
	if err != nil {
		return 0, err
	}
	if _, err := os.Stat(dir); err == nil {
		if loadHubKept(dir).Recover {
			err = os.RemoveAll(dir)
		} else {
			_, err = hubFolderAside(dir, "")
		}
		if err != nil {
			return 0, fmt.Errorf("couldn't make the hub's folder anew: %w", err)
		}
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		return 0, fmt.Errorf("the folder %s is in the way: move it away", dir)
	}
	port := 0
	if s.Port != 0 {
		port = hubPortOf(s.Port)
	} else if port, err = pickHubPort(); err != nil {
		return 0, err
	}
	if err := saveHubKept(dir, hubKept{Port: port, Recover: true}); err != nil || len(s.Door) == 0 {
		return port, err
	}
	return port, relay.KeepDoorKey(dir, s.Door)
}

// recoverHubGone stops the hub of a recovery given up, or gone through another
// hub, and removes its folder off the program's goroutine. then is called after,
// nil for nothing.
func (a *app) recoverHubGone(then func()) {
	closed := a.hubLetGo()
	a.hub.problem, a.hub.port, a.hub.kept, a.hub.keptRead, a.hub.plan = "", 0, hubKept{}, false, nil
	const busy = "Tidying up…"
	if a.net.busy == "" {
		a.net.busy = busy
	}
	a.netStep(func(context.Context) error {
		closed()
		dir, err := a.hubDir()
		if err != nil || !loadHubKept(dir).Recover {
			return err
		}
		return os.RemoveAll(dir)
	}, func(err error) {
		if a.hub.keptRead = false; a.net.busy == busy {
			a.net.busy = ""
		}
		if err != nil {
			log.Printf("network: recover: remove the folder of the hub given up: %v", err)
		}
		if then != nil {
			then()
		}
	})
}

// recoverLooks looks again for a hub that still runs, while nobody came: it may
// have been off, or starting.
func (a *app) recoverLooks(ctx context.Context, r *netmember.Rescue, again time.Duration) {
	sheet := make(chan *network.Sheet, 1)
	for sleepFor(ctx, again) {
		a.toLoop(func() {
			re := &a.net.recover
			if re.r != r || re.state.Found || a.net.busy != "" || re.sheet.Port == 0 {
				sheet <- nil
				return
			}
			s := re.sheet
			sheet <- &s
		})
		var s *network.Sheet
		select {
		case s = <-sheet:
		case <-ctx.Done():
			return
		}
		if s == nil {
			continue
		}
		if _, err := r.TakeHub(ctx, s.SheetFacts); err != nil {
			log.Printf("network: recover: %v", err)
		}
	}
}

// recoverStop gives the recovery up. What was typed stays in the form, as one
// wrong letter in it is often why nobody came.
func (a *app) recoverStop() {
	re := &a.net.recover
	if re.cancel != nil {
		// What it ends says the rest.
		re.cancel()
		re.cancel = nil
		a.net.busy = "Stopping…"
		return
	}
	if re.r == nil {
		if a.net.busy != "" {
			return
		}
		// Back from the form.
		*re = recoverHere{fills: re.fills, locked: re.locked}
		if a.net.form == recoverForm {
			a.netProblem(recoverForm, nil)
		}
		return
	}
	if a.net.busy != "" {
		return
	}
	r, items, kept := re.r, []string{re.item, re.vaultItem}, false
	re.stop()
	a.net.busy = "Stopping…"
	a.netStep(func(context.Context) error {
		// It may wait for a step that asks a hub.
		kept = !r.Stop()
		return nil
	}, func(error) {
		a.net.busy = ""
		if a.net.recover.r != r {
			return
		}
		*re = recoverHere{fills: re.fills + 1, typed: re.typed, file: re.file, fileName: re.fileName, noDialog: re.noDialog, locked: re.locked}
		a.net.info = netmember.Info{}
		a.netProblem(recoverForm, nil)
		if kept {
			// A hub may have taken what was signed: it is asked until that is
			// known.
			if root, err := a.networkRoot(); err == nil {
				a.recoverGoOn(root)
			}
			return
		}
		a.recoverDropKey(items...)
		a.recoverHubGone(nil)
		log.Printf("network: recover: given up, and nothing changed")
	})
}

// recoverOpen takes a file: a recovery sheet for the form, or a backup file.
func (a *app) recoverOpen(in NetworkRecoverOpen) {
	if in.Path != "" {
		a.recoverFile(in.Path)
		return
	}
	w := a.winByID(in.Window)
	if w == nil || w.gone {
		return
	}
	c, kinds := w.c, []driver.FileFilter{bothKinds, anyKind}
	if a.net.recover.r != nil {
		kinds = []driver.FileFilter{backupKind, anyKind}
	}
	go func() {
		paths, err := c.ChooseFiles(a.ctx, driver.ChooseOptions{Title: "Open a recovery sheet or a backup file", Filters: kinds})
		a.toLoop(func() {
			switch {
			case noDialog(err):
				a.net.recover.noDialog = true
				log.Printf("network: no dialog to choose a file in, so its path is asked for: %v", err)
			case len(paths) > 0:
				a.recoverFile(paths[0])
			}
			a.showNetwork()
		})
	}()
}

// recoverFile takes the file at path.
func (a *app) recoverFile(path string) {
	r, name := a.net.recover.r, filepath.Base(path)
	if a.net.busy != "" || a.net.m != nil {
		return
	}
	a.netProblem(recoverForm, nil)
	a.net.busy = "Reading " + name + "…"
	var b []byte
	a.netStep(func(context.Context) (err error) {
		if b, err = readMost(path, network.MostBackup); err != nil {
			return fmt.Errorf("the file %s couldn't be read: %w", name, err)
		}
		if r == nil {
			return nil
		}
		if !network.IsBackup(b) {
			return fmt.Errorf("the file %s is not a backup file of kakel", name)
		}
		if err := r.TakeFile(b); err != nil {
			return fmt.Errorf("the file %s: %w", name, err)
		}
		return nil
	}, func(err error) {
		a.netProblem(recoverForm, err)
		re := &a.net.recover
		if err != nil || re.r != r || r != nil {
			return
		}
		if network.IsBackup(b) {
			re.file, re.fileName = b, name
			return
		}
		if _, err := network.FindRecoveryCode(string(b[:min(len(b), 1<<16)])); err != nil {
			a.netProblem(recoverForm, fmt.Errorf("the file %s is no recovery sheet, and no backup file of kakel", name))
			return
		}
		re.typed = NetworkRecover{Code: string(b[:min(len(b), 1<<16)])}
		re.fills++
	})
}

const recoverBusy = "Recovering the network…"

// recoverGo lists the network that was found, and signs the list once its user
// says who stays.
func (a *app) recoverGo() {
	re := &a.net.recover
	r := re.r
	if r == nil || a.net.busy != "" {
		return
	}
	if re.admin != nil {
		// Signed already: it is asked again whether the hub took it.
		a.recoverSign(r, netmember.RescueSign{Admin: re.admin, AdminItem: re.item, Vault: re.vault, VaultItem: re.vaultItem})
		return
	}
	if !re.state.Found {
		a.netProblem(recoverForm, netmember.ErrNothingYet)
		return
	}
	a.netProblem(recoverForm, nil)
	a.net.busy = "Reading who is in the network…"
	ctx, cancel := context.WithCancel(a.ctx)
	re.cancel = cancel
	paper, port, gone := re.paper, a.hub.port, slices.Clone(re.gone)
	var look netmember.SheetLook
	var as recoverAs
	var names map[string]string
	a.netStep(func(context.Context) (err error) {
		// A copy brings the names last.
		r.Settle(ctx)
		if look, as, err = recoverLook(ctx, r, paper, port, gone); err != nil {
			return err
		}
		r.Settle(ctx)
		names = rescueNames(r)
		return nil
	}, func(err error) {
		given := ctx.Err() != nil
		cancel()
		a.net.busy = ""
		if a.net.recover.r != r {
			return
		}
		re.cancel = nil
		var silent *errSilent
		switch {
		case given:
			// Cancel gives the recovery up, also while it reads.
			a.recoverStop()
			return
		case errors.As(err, &silent):
			a.recoverStands(silent.state)
			a.recoverSilentAsk(r, silent)
			return
		case err != nil:
			a.netProblem(recoverForm, err)
			return
		}
		a.recoverNamed(names)
		a.recoverStands(as.state)
		if a.net.info.Name = as.state.Name; a.net.info.Name == "" {
			a.net.info.Name = re.sheet.Name
		}
		a.recoverList(r, look, as)
	})
}

// recoverSilentAsk says that the hub or relay that gave the network is silent as
// its list is made, or refuses the sheet. Whether it stays is its user's to say:
// the list says what is signed only once that is known.
func (a *app) recoverSilentAsk(r *netmember.Rescue, e *errSilent) {
	const again = "Try again"
	gone, title, says := "It is gone for good", "Your hub doesn't answer", capital(e.Error())
	it, they := "it", "it"
	if e.state.Through.Hub == nil {
		title = "Your hub doesn't answer"
	}
	if len(e.state.Living) > 1 {
		var names []string
		for _, rl := range e.state.Living {
			names = append(names, a.livingCalled(rl))
		}
		gone, title, says = "They are gone for good", "Nothing answers now", capital(wordsAnd(names))+" don't answer now"
		it, they = "one of them", "they"
	}
	becomes := "Then this computer becomes the hub, and you see who is in the network before anything is signed."
	text := ""
	if e.refuses {
		gone, title, says = "Go on without it", "Your recovery sheet is refused", capital(throughWords(e.state))+" doesn't take your recovery sheet now"
		text = says + ". It did before. Nothing has changed.\n\nIs there a newer sheet? Cancel, and use that.\n\nIs yours the newest? Go on without what refuses it. " + becomes
	} else {
		text = says + ". The network was read there before. Nothing has changed.\n\nOff, or cut off from the network? Turn " + it + " on, and try again.\n\n" +
			"Lost or broken, so that " + they + " won't run again? " + becomes
	}
	if len(e.state.Holding) > 0 {
		text += " The names of your computers, and all else that only " + they + " kept, are lost then."
	}
	log.Printf("network: recover: %s", says)
	go func() {
		ans, err := a.ask(a.ctx, Ask{Title: title, Text: text, Choose: []string{again, gone}, FirstIsSafe: true, No: "Cancel", Icon: "network"})
		if err != nil || len(ans.Answers) == 0 {
			return
		}
		choice := ans.Answers[len(ans.Answers)-1]
		a.toLoop(func() {
			if a.net.recover.r != r || a.net.busy != "" {
				return
			}
			if choice == again {
				a.recoverGo()
			} else {
				a.recoverWithout(r, e.state.Living)
			}
			a.showNetwork()
		})
	}()
}

// livingCalled is rl, which gave the network, in a sentence.
func (a *app) livingCalled(rl network.Relay) string {
	if rl.Hub == nil {
		return "the hub at " + rl.Where()
	}
	return a.hubCalled(rl)
}

// recoverWithout goes on without the hubs and relays rls, as their user says
// that they are gone for good: this computer becomes the hub, and then the list
// says what is signed.
func (a *app) recoverWithout(r *netmember.Rescue, rls []network.Relay) {
	re := &a.net.recover
	var pins [][]byte
	for _, rl := range rls {
		pins = append(pins, rl.Pin)
		log.Printf("network: recover: goes on without %s, as its user says that it is gone for good", a.livingCalled(rl))
	}
	re.gone = append(re.gone, rls...)
	a.netProblem(recoverForm, nil)
	a.net.busy = "Going on without it…"
	if len(rls) > 1 {
		a.net.busy = "Going on without them…"
	}
	var st netmember.RescueState
	a.netStep(func(context.Context) error {
		r.GoneForGood(pins...)
		st = r.State()
		return nil
	}, func(error) {
		a.net.busy = ""
		if a.net.recover.r != r {
			return
		}
		re.next = true
		a.recoverStands(st)
		if re.folder || a.hub.srv != nil || a.hub.problem != "" {
			a.recoverNext()
		}
	})
}

// recoverList shows look, the network as it was found, for its user to say who
// stays, and what this computer becomes.
func (a *app) recoverList(r *netmember.Rescue, look netmember.SheetLook, as recoverAs) {
	rows := a.recoverRows(look, as, netmember.Now())
	text := []string{sheetListSays + " Untick each computer that is lost: whoever has it can't get in then. Untick too what a lost computer let in or added, if you don't know it."}
	if s := a.recoverListWords(look, as); s != "" {
		text = append(text, s)
	}
	if s := a.sheetListWords(look, ""); s != "" {
		text = append(text, s)
	}
	id := a.sheetListShow(look, rows, "Who stays in "+hubNetName(a.net.info.Name)+"?", "Recover the network", strings.Join(text, "\n\n"), func(look netmember.SheetLook) {
		a.net.recover.list = nil
		if a.net.recover.r == r && a.net.busy == "" {
			a.recoverLeaves(r, look, as)
			a.showNetwork()
		}
	}, func() { a.net.recover.list = nil })
	a.net.recover.list = &recoverListed{id: id, look: look, as: as}
}

// recoverLeaves asks once more when look leaves a hub or relay out that has
// names and records that it didn't hand over, and goes on to sign.
func (a *app) recoverLeaves(r *netmember.Rescue, look netmember.SheetLook, as recoverAs) {
	out := look.Leaving(as.state.Holding)
	if len(out) == 0 {
		a.recoverWithKey(r, look, as, false)
		return
	}
	var names []string
	for _, rl := range out {
		names = append(names, a.livingCalled(rl))
	}
	what, has, it := wordsAnd(names), "has", "it"
	if len(out) > 1 {
		has, it = "have", "them"
	}
	becomes := ""
	if here, _ := as.signs(look); here {
		// No row said so, as they said that this one has to stay.
		becomes = strings.TrimSpace("This computer becomes the hub then, " + as.where() + ". " + sentences(as.notes()))
		becomes = "\n\n" + becomes
	}
	var id uint64
	id = a.askStays(Ask{Title: "Leave " + it + " out now?", Yes: "Leave " + it + " out", No: "Go back to the list", Danger: true,
		Text: capital(what) + " " + has + " the names of your computers, and all else that your network keeps. An older kakel hands that over only once this computer is in the network. " +
			"Leave " + it + " out now, and what only " + it + " had is lost.\n\nGo back, and tick " + it + ", to keep all of it. You can remove " + it + " afterwards. " +
			"Is " + it + " not yours? Then leave " + it + " out." + becomes}, func(ans AskAnswered) {
		if ans.Ticking {
			return
		}
		a.dropAsk(id)
		if a.net.recover.r != r || a.net.busy != "" {
			return
		}
		if !ans.Yes {
			a.recoverList(r, look, as)
			return
		}
		log.Printf("network: recover: %s left out before the records came, as its user says", what)
		a.recoverWithKey(r, look, as, true)
		a.showNetwork()
	})
}

// recoverWithKey makes the admin key of this computer, and has look signed, as
// the list said (recoverAs). leavesOut says that its user was told what is lost
// with a hub or relay that goes.
func (a *app) recoverWithKey(r *netmember.Rescue, look netmember.SheetLook, as recoverAs, leavesOut bool) {
	// Secrets that are there and locked are unlocked now: the page says that
	// it waits for that.
	var stayed func()
	waits := false
	if v, err := a.vault(); err == nil && v.Exists() {
		waits = v.Locked()
		stayed = func() {
			a.net.busy = ""
			a.netProblem(recoverForm, errors.New("your secrets stayed locked, so nothing was signed. Click Next to try again"))
			a.showNetwork()
		}
	}
	if waits {
		a.net.busy = "Waiting for you to unlock your secrets…"
	}
	a.withSecretsOr("Couldn't recover the network", func(v *secrets.Vault) error {
		if waits {
			a.net.busy = ""
		}
		re := &a.net.recover
		if re.r != r || a.net.busy != "" {
			return nil
		}
		here, old := as.signs(look)
		srv, port := a.hub.srv, a.hub.port
		if here && srv == nil {
			msg := "this computer can't be the hub, as " + a.noHubWhy()
			if len(as.alive) > 0 {
				msg += ". Nothing was signed. Click Next, and keep one ticked that still runs"
			}
			a.netProblem(recoverForm, errors.New(msg))
			return nil
		}
		a.netProblem(recoverForm, nil)
		a.net.busy = recoverBusy
		req := netmember.RescueSign{Look: look, Door: re.sheet.Door, Old: old, LeavesOut: leavesOut}
		a.netStep(func(context.Context) (err error) {
			if here {
				if req.Hub = as.hub(srv, r.Member().Told().Device, port); len(req.Door) == 0 {
					dir, err := a.hubDir()
					if err != nil {
						return err
					}
					if req.Door, err = relay.KeptDoorKey(dir); err != nil {
						return err
					}
				}
			}
			if req.Admin, err = netmember.NewAdminKey(); err != nil {
				return err
			}
			it, err := v.Put(secrets.Item{Name: "Network admin key", Kind: secrets.NetworkAdminKey,
				Notes: "Signs which kakels are in your network."}, encodeAdmin(req.Admin))
			req.AdminItem = it.ID
			if err != nil {
				return err
			}
			vault, item, err := a.vaultKeyMake(v)
			if err != nil {
				return errors.Join(err, v.Remove(it.ID))
			}
			req.Vault, req.VaultItem = vault.PublicKey(), item
			return nil
		}, func(err error) {
			a.net.busy = ""
			switch {
			case a.net.recover.r != r:
				a.recoverDropKey(req.AdminItem, req.VaultItem)
			case err != nil:
				a.netProblem(recoverForm, err)
			default:
				re.item, re.vaultItem = req.AdminItem, req.VaultItem
				a.recoverSign(r, req)
			}
		})
		return nil
	}, stayed)
}

// hubDirOr is hubDir, "" when there is none.
func (a *app) hubDirOr() string {
	dir, _ := a.hubDir()
	return dir
}

// recoverNotSigned takes the keys made out of the vault again.
func (a *app) recoverNotSigned() {
	re := &a.net.recover
	a.recoverDropKey(re.item, re.vaultItem)
	re.item, re.admin, re.vaultItem, re.vault = "", nil, "", nil
}

// recoverSign signs, and takes the network then.
func (a *app) recoverSign(r *netmember.Rescue, req netmember.RescueSign) {
	re := &a.net.recover
	srv, port := a.hub.srv, a.hub.port
	a.netProblem(recoverForm, nil)
	a.net.busy = recoverBusy
	var m *netmember.Member
	var out netmember.Removal
	var hubErr error
	// Who could open the synced secrets, of those the list leaves out: this
	// computer opens them after it, and so did they.
	var w goneWatch
	if top := req.Look.Top; top != nil {
		// This computer isn't among them yet: each one could.
		w = goneWatchOf(top, "", nil)
		for _, rd := range top.SecretsReaders() {
			w.Readers = append(w.Readers, rd.Device)
		}
		w.Wait = true
	}
	here := false
	a.netStep(func(ctx context.Context) error {
		if len(req.Hub.Pin) > 0 {
			a.recoverHubOn(true)
		}
		if w.Network != "" {
			a.watchGone(w)
		}
		var err error
		if m, out, err = r.Sign(ctx, req); err != nil {
			if !signedStill(err) {
				a.recoverHubOn(false)
			}
			return err
		}
		here = m.SecretsNow().Here
		hubErr = a.recoverFound(m, srv, port)
		return nil
	}, func(err error) {
		a.net.busy = ""
		if a.hub.srv != nil {
			a.hub.keptRead = false
		}
		if a.net.recover.r != r {
			return
		}
		switch {
		case signedStill(err):
			re.admin, re.item, re.vault, re.vaultItem = req.Admin, req.AdminItem, req.Vault, req.VaultItem
			a.netProblem(recoverForm, errors.New(signedWords(err, "Click Next to")))
			return
		case errors.Is(err, netmember.ErrNobodyTook):
			a.unwatchGone()
			a.recoverNotSigned()
			a.netProblem(recoverForm, fmt.Errorf("%w. Click Next to see who is in the network, and sign again", err))
			return
		case err != nil:
			a.unwatchGone()
			a.recoverNotSigned()
			if !errors.Is(err, netmember.ErrSheetReplaced) {
				err = fmt.Errorf("%w. Nothing changed. Click Next to see who is in the network, and sign again", err)
			}
			a.netProblem(recoverForm, err)
			return
		}
		re.stop()
		a.net.recover = recoverHere{fills: re.fills}
		a.netProblem(recoverForm, nil)
		a.recoverDone(m, out.Lost, hubErr, req.Look.Top != nil && !hasHub(req.Look.Top))
		if !here {
			a.unwatchGone()
			return
		}
		// What they could read comes here with the next syncs: the list is
		// filled once it has.
		a.goneListed(w, devicesOf(out.Gone))
	})
}

// recoverFound gives the hub srv, which runs here on port, the network that m
// was recovered with, when that names it. Until then it turns everybody away. It
// runs off the program's goroutine.
func (a *app) recoverFound(m *netmember.Member, srv *relay.NetworkServer, port int) error {
	if srv == nil || srv.Owned() {
		return nil
	}
	now, err := m.Roster()
	if err != nil {
		return err
	}
	own := now.RelayByPin(srv.Pin())
	if own == nil {
		return nil
	}
	a.hubOnLoopback(m, *own, port)
	return m.FoundHub(srv)
}

// recoverHubOn notes, off the program's goroutine, that this computer is the hub
// once the recovery is signed: a kakel that stops then goes on as the hub when
// it starts. Until the network names it, the folder is still the recovery's, and
// goes when nothing was signed (hubTake, recoverHubGone).
func (a *app) recoverHubOn(on bool) {
	if dir, err := a.hubDir(); err != nil || !loadHubKept(dir).Recover {
		return
	}
	a.hubKeepQuietly(func(k *hubKept) { k.On = on })
}

// signedStill reports whether err leaves what was signed in force, or perhaps in
// force: the admin key made for it is kept, and it is tried again.
func signedStill(err error) bool {
	return errors.Is(err, netmember.ErrUnsure) || errors.Is(err, netmember.ErrRescueWaits) || errors.Is(err, netmember.ErrNotKept)
}

// signedWords say what err means for what was signed, and try what to do: as
// "Click Next to".
func signedWords(err error, try string) string {
	switch {
	case errors.Is(err, netmember.ErrNotKept):
		return err.Error() + ". What was signed is kept. See that its disk has room, that kakel may write there, and that no other program has its folder open. " + try + " try again"
	case errors.Is(err, netmember.ErrRescueWaits):
		return err.Error() + ". What was signed is kept, with your new recovery sheet. " + try + " ask again"
	}
	return "it isn't known whether the hub took the recovery, as its answer was lost. " + try + " ask it again"
}

// hasHub reports whether r names a hub.
func hasHub(r *network.Roster) bool {
	return slices.ContainsFunc(r.Relays, func(rl network.Relay) bool { return rl.Hub != nil })
}

// recoverDone follows a recovery that stands: the network is this computer's,
// with its hub when it runs one, and the new sheet is shown. alone says that the
// network had no hub before, so its computers look for none.
func (a *app) recoverDone(m *netmember.Member, lost netmember.Lost, hubErr error, alone bool) {
	if hubErr != nil {
		log.Printf("network: recovered, and the network names this computer its hub, but it can't serve yet: %v", hubErr)
		a.hubClose()
	}
	a.netTake(m)
	name := hubNetName(a.net.info.Name)
	log.Printf("network: %s is recovered", name)
	phones := ""
	rl, named := a.hubNamed(a.net.roster)
	body := "Your computers find it by themselves."
	switch {
	case hubErr != nil:
		a.failed("The hub here didn't start", "The network names this computer its hub now. Turn the hub on in Settings › Network. "+capital(hubErr.Error()))
	case named && a.hub.srv != nil:
		a.hub.srv.SetHubHosts(rl.Hub.Hosts)
		a.hubBeside(m, rl)
		netmember.HubPool().Moved()
		a.hubTray()
		a.hubCheckFirewall()
		a.netStep(func(ctx context.Context) error { return m.FillHub(ctx, rl) }, func(err error) {
			if err != nil {
				log.Printf("network: recovered, but the hub here wasn't given all of it yet: it is on the next sync: %v", err)
			}
		})
		body = "This computer is its hub now. " + a.hubForwardWords(rl.Hub.Port)
		if alone {
			body = "This computer is its hub now. The network had only an older hub, with no UDP port, so your other computers don't find this one by themselves: on each, leave the network, and invite it again."
		}
		// Its key for phones went with the old hub.
		phones = a.phonesRescan()
	}
	if code, ok := m.NewCode(); ok {
		a.net.code, a.net.sheet = code.String(), &newSheet{phones: phones}
	}
	a.worked(name+" is recovered", body, "")
	a.sheetSaidLost(lost)
	a.netWake()
}

// recoverGoOn goes on with a recovery that kakel stopped in the middle of.
func (a *app) recoverGoOn(root string) {
	a.net.busy = "Going on with the recovery…"
	if a.net.keptAgain != nil {
		a.net.keptAgain.Stop()
	}
	var m *netmember.Member
	var items []string
	stand := netmember.RescueNone
	// Given up in this run of kakel, its hub may run here still.
	srv, port := a.hub.srv, a.hub.port
	var hubErr error
	a.netStep(func(ctx context.Context) (err error) {
		stand = netmember.HowRescue(root)
		if m, items, err = netmember.ResumeRescue(ctx, root); err == nil && m != nil {
			hubErr = a.recoverFound(m, srv, port)
		}
		return err
	}, func(err error) {
		a.net.busy = ""
		switch {
		case a.net.m != nil:
			a.netKeeps(nil)
		case signedStill(err):
			a.netKeeps(err)
			a.net.kept = capital(signedWords(err, "kakel goes on by itself to")) + "."
			// Said once, and not each time it is asked.
			if p := errors.New(signedWords(err, "kakel goes on by itself to")); a.net.form != recoverForm || !strings.HasPrefix(a.net.problem, capital(p.Error())) {
				a.netProblem(recoverForm, p)
			}
			a.net.keptAgain = time.AfterFunc(recoverAskAgain, func() {
				a.toLoop(func() {
					if a.net.m == nil && a.net.recover.r == nil && a.net.busy == "" && netmember.Rescuing(root) {
						a.recoverGoOn(root)
						a.showNetwork()
					}
				})
			})
		case m != nil:
			a.netKeeps(nil)
			if a.net.form == recoverForm {
				a.netProblem(recoverForm, nil)
			}
			if a.hub.srv != nil {
				a.hub.keptRead = false
			}
			a.recoverDone(m, netmember.Lost{}, hubErr, false)
		case err != nil && stand > netmember.RescueUnsigned:
			// As while the keyring is locked: nobody but its user can say when that
			// is over.
			a.netKeeps(err)
			a.net.keptStuck = true
			if a.net.keptSaid != a.net.kept {
				a.net.keptSaid = a.net.kept
				a.failed("Couldn't go on with the recovery", a.net.kept+
					" Open Settings › Network: Try again goes on with it once its keys are back, and Set aside… lets you create, join or recover a network here.")
			}
		case err != nil:
			a.failed("Couldn't go on with the recovery", reason(err))
		default:
			a.netKeeps(nil)
			if a.net.form == recoverForm {
				a.netProblem(recoverForm, nil)
			}
			a.recoverHubGone(nil)
			a.recoverDropKey(items...)
			why := "Nothing was signed, so nothing changed."
			if stand == netmember.RescueSigned {
				why = "It was signed, but your hub was asked, and didn't take it, so nothing changed."
			}
			a.failed("The recovery was stopped", why+" Start again in Settings › Network, Recover a network.")
		}
	})
}

// recoverState is Recover a network, as it is shown.
func (a *app) recoverState() NetRecover {
	re := &a.net.recover
	out := NetRecover{Fill: re.typed, Fills: re.fills, File: re.fileName, NoDialog: re.noDialog, Stops: re.cancel != nil, Locked: re.locked}
	if re.r == nil || !re.waits {
		v, err := a.vault()
		out.Pass = re.locked || err == nil && !v.Exists()
		return out
	}
	st := re.state
	out.On, out.Ready, out.Through = true, st.Found, throughWords(st)
	out.Name = re.sheet.Name
	if st.Name != "" {
		out.Name = st.Name
	}
	if out.Through == "" {
		out.Port, out.At = a.hub.port, hubAtHome(a.hub.port)
		out.Problem, out.Firewall = a.hub.problem, slices.Clone(a.hub.firewall)
		if len(re.paper.Door) > 0 && re.paper.Port != 0 {
			out.Door = network.DoorKeyLetters(re.paper.Door)
		}
		out.Alone = st.Found && st.Hubless
	}
	for _, f := range st.From {
		x := NetRecoverFrom{ID: "at " + f.Where, Says: "What runs at " + f.Where + " gave what it has.", Done: f.Whole}
		switch {
		case f.File:
			x.ID, x.Says = "file", "The backup file, saved "+backupAge(f.Made, time.Now())+". What came later isn't in it."
		case f.Device != "":
			out.Kakels++
			x.ID, x.Says = f.Device, a.recoverCalled(f)+" handed over its copy."
			if !f.Whole {
				x.Says = a.recoverCalled(f) + " is handing over its copy…"
			}
		}
		out.From = append(out.From, x)
	}
	switch {
	case st.Replaced:
		out.Warn = "This recovery sheet was replaced by a newer one, as a computer that called proved. Use the newest sheet."
	case st.Refused != "":
		out.Warn = "A computer called, and its copy wasn't taken: " + strings.TrimPrefix(st.Refused, "network: ") + "."
	case st.Hub != "" && out.Through == "":
		out.Warn = st.Hub
	case st.Closed > 0:
		out.Warn = strconv.Itoa(st.Closed) + " of " + strconv.Itoa(st.Records) + " entries can't be opened yet. Another of your computers may have the key to them."
	}
	return out
}

// recoverCalled is what the kakel that gave a copy is called, to start a
// sentence with.
func (a *app) recoverCalled(f netmember.RescueFrom) string {
	if f.Name != "" {
		return f.Name
	}
	return a.kakelListed(f.Device)
}

// SheetReads is what kakel reads in text, the recovery sheet typed or pasted
// so far, for the form: says in words, "" for nothing yet, and lacks that the
// code is there but not all that finds the other computers.
func SheetReads(text string) (says string, lacks bool) {
	s, bad, err := readSheet(text)
	if err != nil {
		return "", false
	}
	if len(bad) > 0 {
		return "The line “" + bad[0] + "” can't be read: check it for typing mistakes.", false
	}
	if s.Relay != "" && s.Port == 0 {
		return "The sheet of " + hubNetName(s.Name) + ", with the hub at " + s.Relay + ".", false
	}
	if s.Port == 0 || len(s.Door) == 0 {
		return "The code is right. This sheet doesn't say all that finds your other computers: type the rest, if you know it. A backup file needs the code alone.", true
	}
	at := "at home"
	if len(s.Hosts) > 0 {
		at = "at " + homeShown(s.Hosts[0])
	}
	return "The sheet of " + hubNetName(s.Name) + ". Its hub was " + at + ", UDP port " + strconv.Itoa(s.Port) + ".", false
}
