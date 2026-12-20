package app

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/gunim/driver"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/secrets"
)

// Recover one (review/network-from-nothing-plan.md, "Everything is lost"), in
// the app: a computer that is in no network takes one back with the recovery
// sheet. It asks a hub that still runs where the sheet says. Where none does,
// it starts a hub of its own there, with the sheet's port and door key, and the
// computers that are left come to it and hand it their copies. A backup file
// gives one too. Then its user is shown the whole network, says who stays, and
// the sheet signs that. The rules are kept in netmember (Rescue): here is what
// the user sees of them.

// The intents of Recover one, from Settings › Network.
type (
	// NetworkRecover starts with Code, the recovery sheet as typed or pasted,
	// whole or its code alone, and with the backup file opened before, if one
	// was. Host, Port and Door are typed for a sheet that doesn't say them.
	// Relay with Fingerprint is a relay or hub that still runs, for a sheet
	// from an older kakel.
	NetworkRecover struct {
		Code, Host, Port, Door string
		Relay, Fingerprint     string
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
	// NetworkRecoverStop gives it up.
	NetworkRecoverStop struct{}
)

// NetRecover is Recover one, as Settings › Network shows it.
type NetRecover struct {
	// Sheet is a sheet read from a file, to fill the field with, and Fills
	// counts them, so the same file twice fills it twice. File names the backup
	// file opened, "" for none.
	Sheet string
	Fills uint64
	File  string
	// NoDialog says that the system has no dialog to choose a file in, so its
	// path is typed.
	NoDialog bool
	// On says that it waits for copies, and the rest is how that stands.
	On bool
	// Name is what the network is called, as far as it is known.
	Name string
	// Through is the hub or relay that still runs, "" when this computer
	// becomes the hub: at Port, and at home at At. Problem says why its hub
	// doesn't run, Firewall what may keep the others out.
	Through  string
	Port     int
	At       string
	Problem  string
	Firewall []string
	// From are those that gave a copy, and Kakels how many of them are
	// computers. Ready says that there is enough to go on.
	From   []NetRecoverFrom
	Kakels int
	Ready  bool
	// Warn says what else was heard, "" for nothing: that the sheet may be an
	// old one, or that a copy couldn't be taken.
	Warn string
}

// NetRecoverFrom is one who gave a copy of the network: Says it in a sentence,
// and Done once all of it is here. ID tells them apart.
type NetRecoverFrom struct {
	ID, Says string
	Done     bool
}

// recoverHere is Recover one under way.
type recoverHere struct {
	// text, fills, file and fileName are what was opened before it starts.
	text     string
	fills    uint64
	file     []byte
	fileName string
	// noDialog says that the system has no dialog to choose a file in.
	noDialog bool
	// r is the recovery, nil before it starts, with sheet, and stop ends what
	// looks for hubs meanwhile. waits says the page of it is shown.
	r     *netmember.Rescue
	sheet network.Sheet
	stop  context.CancelFunc
	waits bool
	// through is where it reads the network from when that isn't this
	// computer's own hub.
	through string
	// state is how far it is, as last told.
	state netmember.RescueState
	// item is the vault's item of the admin key made for it, and admin the
	// key, kept for another try when it isn't known whether the hub took it.
	item  string
	admin ed25519.PrivateKey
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

// handleRecover carries out an intent of Recover one, and reports whether it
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

// recoverSheet is what is typed, as a sheet.
func recoverSheet(in NetworkRecover) (network.Sheet, error) {
	s, bad, err := network.ReadSheet(in.Code)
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
			a.netProblem(recoverForm, fmt.Errorf("the relay on the sheet can't be read: %w", err))
			return
		}
	}
	root, err := a.networkRoot()
	if err != nil {
		a.netProblem(recoverForm, err)
		return
	}
	a.netProblem(recoverForm, nil)
	file := re.file
	a.net.busy = "Looking for your network…"
	ctx, stop := context.WithCancel(a.ctx)
	var r *netmember.Rescue
	var state netmember.RescueState
	through := ""
	a.netStep(func(context.Context) (err error) {
		defer func() {
			if err != nil && r != nil {
				r.Stop()
			}
		}()
		if r, err = netmember.NewRescue(root, deviceName(), sheet.Code, func() { a.recoverHeard(ctx) }); err != nil {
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
			} else {
				through = typed.Address
			}
		} else {
			found, err := r.TakeHub(ctx, sheet.SheetFacts)
			if err != nil {
				return err
			}
			if found {
				through = hubWhere(sheet)
			}
		}
		state = r.State()
		if !state.Found && (sheet.Port == 0 || len(sheet.Door) == 0) {
			return errors.New("the code alone isn't enough to find your other computers. Type the UDP port and the door key that the sheet says too, or open a backup file")
		}
		return nil
	}, func(err error) {
		if err != nil || a.net.m != nil {
			stop()
			if err == nil {
				// In a network by another way meanwhile.
				go r.Stop()
			}
			a.netProblem(recoverForm, err)
			return
		}
		a.net.busy = ""
		re.r, re.sheet, re.stop, re.state, re.through, re.waits = r, sheet, stop, state, through, true
		if through != "" {
			log.Printf("network: recover: %s still runs, and gave the network", through)
			return
		}
		a.recoverHub(true)
		go a.recoverLooks(ctx, r)
	})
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

// hubWhere is where the sheet says the hub is, for a person.
func hubWhere(s network.Sheet) string {
	if len(s.Hosts) == 0 {
		return "the hub at home"
	}
	return "the hub at " + s.Hosts[0]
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
			st := r.State()
			a.toLoop(func() {
				if a.net.recover.r == r {
					a.net.recover.state = st
					a.showNetwork()
				}
			})
		}()
	})
}

// recoverHub starts the hub that the computers that are left come to, in the
// old one's place. first says that its folder is made. While its port is taken,
// it is tried again.
func (a *app) recoverHub(first bool) {
	re := &a.net.recover
	if first {
		if err := a.recoverFolder(re.sheet); err != nil {
			a.hub.problem = capital(err.Error())
			log.Printf("network: recover: %v", err)
			return
		}
	}
	if err := a.hubOpen(); err == nil {
		log.Printf("network: recover: a hub in the old one's place waits for the computers that are left, on UDP port %d", a.hub.port)
		return
	}
	r := re.r
	time.AfterFunc(recoverHubAgain, func() {
		a.toLoop(func() {
			if a.net.recover.r == r && a.hub.srv == nil && a.net.recover.through == "" {
				a.recoverHub(false)
				a.showNetwork()
			}
		})
	})
}

// recoverFolder makes the hub's folder for a recovery: the old hub's port and
// door key, which the others know. What was there before is set aside.
func (a *app) recoverFolder(s network.Sheet) error {
	dir, err := a.hubDir()
	if err != nil {
		return err
	}
	if _, err := os.Stat(dir); err == nil {
		if loadHubKept(dir).Recover {
			err = os.RemoveAll(dir)
		} else {
			a.hubSetAside("")
		}
		if err != nil {
			return fmt.Errorf("couldn't make the hub's folder anew: %w", err)
		}
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the folder %s is in the way: move it away", dir)
	}
	port := 0
	if s.Port != 0 {
		port = hubPortOf(s.Port)
	} else if port, err = pickHubPort(); err != nil {
		return err
	}
	k := hubKept{Port: port, Recover: true}
	a.hub.kept, a.hub.keptRead, a.hub.port = k, true, port
	if err := saveHubKept(dir, k); err != nil || len(s.Door) == 0 {
		return err
	}
	return relay.KeepDoorKey(dir, s.Door)
}

// recoverHubGone stops the hub of a recovery given up, and removes its folder.
func (a *app) recoverHubGone() {
	a.hubClose()
	a.hub.problem, a.hub.port, a.hub.kept, a.hub.keptRead, a.hub.plan = "", 0, hubKept{}, false, nil
	dir, err := a.hubDir()
	if err != nil || !loadHubKept(dir).Recover {
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		log.Printf("network: recover: remove the folder of the hub given up: %v", err)
	}
}

// recoverLooks looks again for a hub that still runs, while nobody came: it may
// have been off, or starting.
func (a *app) recoverLooks(ctx context.Context, r *netmember.Rescue) {
	sheet := make(chan *network.Sheet, 1)
	for sleepFor(ctx, recoverLookAgain) {
		a.toLoop(func() {
			re := &a.net.recover
			if re.r != r || re.state.Found || a.net.busy != "" {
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
		found, err := r.TakeHub(ctx, s.SheetFacts)
		if err != nil {
			log.Printf("network: recover: %v", err)
		}
		if !found {
			continue
		}
		a.toLoop(func() {
			re := &a.net.recover
			if re.r != r {
				return
			}
			re.through = hubWhere(*s)
			log.Printf("network: recover: %s answers, and gave the network", re.through)
			a.recoverHubGone()
			a.showNetwork()
		})
		return
	}
}

// recoverStop gives the recovery up.
func (a *app) recoverStop() {
	re := &a.net.recover
	if re.r == nil {
		// Back from the form.
		*re = recoverHere{fills: re.fills}
		if a.net.form == recoverForm {
			a.netProblem(recoverForm, nil)
		}
		return
	}
	if a.net.busy != "" {
		return
	}
	r, item, root := re.r, re.item, ""
	re.stop()
	*re = recoverHere{fills: re.fills, file: re.file, fileName: re.fileName}
	a.net.info = netmember.Info{}
	if !r.Stop() {
		// A hub may have taken what was signed: it is asked until that is
		// known.
		root, _ = a.networkRoot()
		a.recoverGoOn(root)
		return
	}
	a.recoverHubGone()
	a.dropAdminItem(item)
	a.netProblem(recoverForm, nil)
	log.Printf("network: recover: given up, and nothing changed")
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
		re.text = string(b[:min(len(b), 1<<16)])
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
		a.recoverSign(r, netmember.RescueSign{Admin: re.admin, AdminItem: re.item})
		return
	}
	if !re.state.Found {
		a.netProblem(recoverForm, netmember.ErrNothingYet)
		return
	}
	a.netProblem(recoverForm, nil)
	a.net.busy = "Reading who is in the network…"
	old := ""
	if re.through == "" {
		if rl, ok := r.Old(re.sheet.SheetFacts); ok {
			old = rl.Address
		}
	}
	var look netmember.SheetLook
	var names map[string]string
	a.netStep(func(ctx context.Context) (err error) {
		if look, err = r.Look(ctx, old); err != nil {
			return err
		}
		m := r.Member()
		names = m.Names()
		for id, b := range m.Phones() {
			if names[id] == "" && b.Name != "" {
				names[id] = b.Name
			}
		}
		return nil
	}, func(err error) {
		a.net.busy = ""
		if a.net.recover.r != r {
			return
		}
		if err != nil {
			a.netProblem(recoverForm, err)
			return
		}
		// The list names them, as they are gone from here.
		if a.net.gone == nil {
			a.net.gone = map[string]string{}
		}
		for id, n := range names {
			a.net.gone[id] = n
		}
		if a.net.info.Name = re.state.Name; a.net.info.Name == "" {
			a.net.info.Name = re.sheet.Name
		}
		a.sheetListAsk(look, "Who stays in "+hubNetName(a.net.info.Name)+"?", "Recover the network", true, func(look netmember.SheetLook) {
			if a.net.recover.r == r && a.net.busy == "" {
				a.recoverWithKey(r, look, old)
				a.showNetwork()
			}
		}, func() {})
	})
}

// recoverWithKey makes the admin key of this computer, and has look signed.
func (a *app) recoverWithKey(r *netmember.Rescue, look netmember.SheetLook, old string) {
	a.withSecrets("Couldn't recover the network", func(v *secrets.Vault) error {
		re := &a.net.recover
		if re.r != r || a.net.busy != "" {
			return nil
		}
		admin, err := netmember.NewAdminKey()
		if err != nil {
			return err
		}
		it, err := v.Put(secrets.Item{Name: "Network admin key", Kind: secrets.NetworkAdminKey,
			Notes: "Signs which kakels are in your network."}, encodeAdmin(admin))
		if err != nil {
			return err
		}
		re.item = it.ID
		req := netmember.RescueSign{Look: look, Admin: admin, AdminItem: it.ID, Old: old, Door: re.sheet.Door}
		if srv := a.hub.srv; re.through == "" {
			if srv == nil {
				a.recoverNotSigned()
				return errors.New("the hub here doesn't run: " + a.hub.problem)
			}
			s := sheetFrom(network.Sheet{}, r)
			if rl, ok := r.Old(re.sheet.SheetFacts); ok {
				// The network knows better than the paper where the hub is.
				s.Hosts = slices.Clone(rl.Hub.Hosts)
			}
			if len(s.Hosts) == 0 {
				s.Hosts = re.sheet.Hosts
			}
			req.Hub = network.Relay{Address: network.HubAddress(), Pin: srv.Pin(),
				Hub: &network.Hub{Device: r.Member().Info.Device, Port: a.hub.port, Hosts: slices.Clone(s.Hosts)}}
			if key, ok := srv.WireGuardKey(); ok {
				req.Hub.WireGuard = &network.RelayWG{Key: key[:], Port: a.hub.port}
			}
			if len(req.Door) == 0 {
				if req.Door, err = relay.KeptDoorKey(a.hubDirOr()); err != nil {
					a.recoverNotSigned()
					return err
				}
			}
		}
		a.recoverSign(r, req)
		return nil
	})
}

// hubDirOr is hubDir, "" when there is none.
func (a *app) hubDirOr() string {
	dir, _ := a.hubDir()
	return dir
}

// recoverNotSigned takes the admin key made out of the vault again.
func (a *app) recoverNotSigned() {
	re := &a.net.recover
	a.dropAdminItem(re.item)
	re.item, re.admin = "", nil
}

// recoverSign signs, and takes the network then.
func (a *app) recoverSign(r *netmember.Rescue, req netmember.RescueSign) {
	re := &a.net.recover
	srv, port := a.hub.srv, a.hub.port
	if re.through != "" {
		srv = nil
	}
	a.netProblem(recoverForm, nil)
	a.net.busy = recoverBusy
	var m *netmember.Member
	var out netmember.Removal
	var hubErr error
	a.netStep(func(ctx context.Context) error {
		if srv != nil {
			// On from here: a kakel that stops now goes on as the hub when it
			// starts, if the network names it.
			a.hubKeepQuietly(func(k *hubKept) { k.On, k.Recover = true, false })
		}
		var err error
		if m, out, err = r.Sign(ctx, req); err != nil {
			if srv != nil && !errors.Is(err, netmember.ErrUnsure) && !errors.Is(err, netmember.ErrRescueWaits) {
				a.hubKeepQuietly(func(k *hubKept) { k.On, k.Recover = false, true })
			}
			return err
		}
		if srv != nil {
			if now, err := m.Roster(); err == nil {
				if own := now.RelayByPin(srv.Pin()); own != nil {
					a.hubOnLoopback(m, *own, port)
				}
			}
			hubErr = m.FoundHub(srv)
		}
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
		case errors.Is(err, netmember.ErrUnsure) || errors.Is(err, netmember.ErrRescueWaits):
			re.admin, re.item = req.Admin, req.AdminItem
			a.netProblem(recoverForm, errors.New("it isn't known whether the hub took the recovery, as its answer was lost. Click Next to ask it again"))
			return
		case err != nil:
			a.recoverNotSigned()
			a.netProblem(recoverForm, err)
			return
		}
		re.stop()
		a.net.recover = recoverHere{fills: re.fills}
		a.netProblem(recoverForm, nil)
		a.recoverDone(m, out.Lost, hubErr)
	})
}

// recoverDone follows a recovery that stands: the network is this computer's,
// with its hub when it runs one, and the new sheet is shown.
func (a *app) recoverDone(m *netmember.Member, lost netmember.Lost, hubErr error) {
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
	var m *netmember.Member
	var item string
	a.netStep(func(ctx context.Context) (err error) {
		m, item, err = netmember.ResumeRescue(ctx, root)
		return err
	}, func(err error) {
		a.net.busy = ""
		switch {
		case a.net.m != nil:
		case errors.Is(err, netmember.ErrRescueWaits):
			a.netProblem(recoverForm, err)
			time.AfterFunc(recoverAskAgain, func() {
				a.toLoop(func() {
					if a.net.m == nil && a.net.recover.r == nil && a.net.busy == "" && netmember.Rescuing(root) {
						a.recoverGoOn(root)
						a.showNetwork()
					}
				})
			})
		case m != nil:
			if err != nil {
				log.Printf("network: recover: %v", err)
			}
			a.recoverDone(m, netmember.Lost{}, nil)
		case err != nil:
			a.failed("Couldn't go on with the recovery", reason(err))
		default:
			a.recoverHubGone()
			a.dropAdminItem(item)
			a.failed("The recovery was stopped", "Nothing was signed, so nothing changed. Start again in Settings › Network, Recover one.")
		}
	})
}

// recoverState is Recover one, as it is shown.
func (a *app) recoverState() NetRecover {
	re := &a.net.recover
	out := NetRecover{Sheet: re.text, Fills: re.fills, File: re.fileName, NoDialog: re.noDialog}
	if re.r == nil || !re.waits {
		return out
	}
	st := re.state
	out.On, out.Ready, out.Through = true, st.Found, re.through
	out.Name = re.sheet.Name
	if st.Name != "" {
		out.Name = st.Name
	}
	if re.through == "" {
		out.Port, out.At = a.hub.port, hubAtHome(a.hub.port)
		out.Problem, out.Firewall = a.hub.problem, slices.Clone(a.hub.firewall)
	}
	for _, f := range st.From {
		x := NetRecoverFrom{ID: "hub", Says: capital(re.through) + " gave what it has.", Done: f.Whole}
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
		out.Warn = "One of your computers says that this recovery sheet was replaced by a newer one. Use the newest sheet, if you have it."
	case st.Refused != "":
		out.Warn = "A copy wasn't taken: " + st.Refused + "."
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
	s, bad, err := network.ReadSheet(text)
	if err != nil {
		return "", false
	}
	if len(bad) > 0 {
		return "The line “" + bad[0] + "” can't be read: check it for typing mistakes.", false
	}
	if s.Relay != "" && s.Port == 0 {
		return "The sheet of " + hubNetName(s.Name) + ", with the relay at " + s.Relay + ".", false
	}
	if s.Port == 0 || len(s.Door) == 0 {
		return "The code is right. This sheet doesn't say all that finds your other computers: type the rest, if you know it. A backup file needs the code alone.", true
	}
	at := "at home"
	if len(s.Hosts) > 0 {
		at = "at " + s.Hosts[0]
	}
	return "The sheet of " + hubNetName(s.Name) + ". Its hub was " + at + ", UDP port " + strconv.Itoa(s.Port) + ".", false
}
