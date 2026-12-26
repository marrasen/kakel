package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
)

// Moving in (#360). A kakel saved before the network, in servers.json
// as a window reached by a relay code or an address, is the same kakel
// as one of the network's devices once that device joins. After one
// yes it moves to the device's card: its name, folder, kept tunnels and
// everything else kept for it go with it, and it leaves servers.json.
//
// The match is by key, never by name: each kakel's device record says
// the host key it served Everything with before it joined, signed with
// that key so no other kakel can claim it, and a slow salted hash of
// its code on a public relay (netmember/served.go). A saved kakel whose
// host key, as known_windows recorded it, is one device's is that
// device. A portable copy carries the host key of the kakel it was made
// from, so two devices may give one key: then the relay code tells them
// apart, and where it can't, nothing is offered.

// hereKakel is what this kakel alone keeps for a kakel of the network,
// in here.json: the name it had while saved here, which its card keeps
// (#360); and whether this kakel forwards its SSH agent to it (#356). It
// is never synced, as a stolen server must not turn on forwarding on a
// laptop. (Older kakels also wrote "from", the ID it was saved under;
// nothing read it, and it is dropped as here.json is written again.)
type hereKakel struct {
	Name         string `json:"name,omitempty"`
	ForwardAgent bool   `json:"forwardAgent,omitempty"`
}

// movingIn is the program's hold on moving saved kakels in.
type movingIn struct {
	// asked are the saved kakels offered to move, by ID: asked once
	// while kakel runs.
	asked map[string]bool
	// told is the host key and code this kakel's device record was last
	// given, so it is written again only when they change.
	told string
	// hashes are the code hashes made for movesIn, by device and code:
	// each takes about 50 ms.
	hashes map[string]string
	// unsure are the saved kakels that match more than one device, by
	// ID, logged once.
	unsure map[string]bool
	// atStart are the kakels of the network to connect to again as
	// kakel starts, once the network knows them: those connected as it
	// last ended.
	atStart []machines.ID
}

// moveInAnswer is the answer to the offer to move saved kakels in: each
// saved kakel ticked, by its ID, and the device it moves to.
type moveInAnswer struct {
	Moves []moveIn
}

// moveIn is one saved kakel to move to the card of device.
type moveIn struct {
	Saved  machines.ID
	Device string
}

// knownWindowsFile is where the windows' host keys are kept.
func (a *app) knownWindowsFile() (string, error) {
	if a.knownWindowsAt != "" {
		return a.knownWindowsAt, nil
	}
	return knownWindows()
}

// servedNow is the host key this kakel serves Everything with and its
// code on a public relay: nil and "" while there is none. Nothing is
// made for it: a kakel that has never served was never saved by another.
func (a *app) servedNow() (host ssh.Signer, code string) {
	if at, _, err := a.servePaths(); err == nil {
		if _, err := os.Stat(at); err == nil {
			if s, err := serve.HostKey(at); err == nil {
				host = s
			} else {
				log.Printf("network: read this kakel's host key, to tell your computers: %v", err)
			}
		}
	}
	if c, _, err := a.relayKept(); err == nil {
		code = c
	}
	return host, code
}

// netTellServed writes this kakel's device record with how it was
// reached before it joined, when that changed, off the program's
// goroutine: the host key, signed to prove this kakel holds it, and a
// slow hash of the code.
func (a *app) netTellServed() {
	m := a.net.cur.Load()
	if m == nil {
		return
	}
	host, code := a.servedNow()
	// The network and this kakel's device ID too: after its keys are
	// replaced, or in another network, the proof is made again.
	told := a.net.info.Network + "|" + a.net.info.Device + "|" + code
	if host != nil {
		told = string(host.PublicKey().Marshal()) + told
	}
	if told == a.moving.told {
		return
	}
	a.moving.told = told
	a.netStep(func(ctx context.Context) error { return m.SetServed(ctx, host, code) }, func(err error) {
		if err != nil {
			a.moving.told = ""
			log.Printf("network: telling your computers how this one was reached before: %v", err)
		}
	})
}

// codeHash is netmember.CodeHash for device's code, kept once made: it
// takes about 50 ms.
func (a *app) codeHash(device, code string) string {
	k := device + "\x00" + code
	if h, ok := a.moving.hashes[k]; ok {
		return h
	}
	h := netmember.CodeHash(a.net.info.Network, device, code)
	if a.moving.hashes == nil {
		a.moving.hashes = map[string]string{}
	}
	a.moving.hashes[k] = h
	return h
}

// movesIn are this kakel's saved kakels that are devices of the
// network, as served says how each device was reached before it joined:
// by ID, in the order saved, with the device each is. Only a host key
// the device proved it holds counts (netmember.ServeKeyOf).
func (a *app) movesIn(served map[string]netmember.Served) (order []machines.ID, to map[machines.ID]string) {
	if a.book == nil || len(served) == 0 || a.net.roster == nil {
		return nil, nil
	}
	at, err := a.knownWindowsFile()
	if err != nil {
		log.Printf("network: find the saved kakels that joined: %v", err)
		return nil, nil
	}
	keys := map[string]ssh.PublicKey{}
	for dev, s := range served {
		if dev == a.net.info.Device {
			continue
		}
		if pk, ok := netmember.ServeKeyOf(a.net.roster, a.net.info.Network, dev, s); ok {
			keys[dev] = pk
		}
	}
	devs := make([]string, 0, len(keys))
	for dev := range keys {
		devs = append(devs, dev)
	}
	slices.Sort(devs)
	to = map[machines.ID]string{}
	for _, h := range a.book.Own() {
		if !h.Window {
			continue
		}
		known, err := remote.KnownKeys([]string{at}, serveAddr(h.ServeAddr()))
		if err != nil {
			log.Printf("network: read the host key of %s: %v", h.Name, err)
			continue
		}
		var match []string
		for _, dev := range devs {
			if slices.ContainsFunc(known, func(k ssh.PublicKey) bool { return bytes.Equal(k.Marshal(), keys[dev].Marshal()) }) {
				match = append(match, dev)
			}
		}
		// A portable copy and the kakel it was made from give one host
		// key: the relay code tells them apart. Each device's hash is
		// salted with its own ID, so it is made for each.
		if len(match) > 1 && h.Code != "" {
			match = slices.DeleteFunc(match, func(dev string) bool {
				return served[dev].CodeHash == "" || served[dev].CodeHash != a.codeHash(dev, h.Code)
			})
		}
		switch {
		case len(match) == 1:
			to[machines.ID(h.ID)] = match[0]
			order = append(order, machines.ID(h.ID))
		case len(match) > 1:
			if a.moving.unsure == nil {
				a.moving.unsure = map[string]bool{}
			}
			if !a.moving.unsure[h.ID] {
				a.moving.unsure[h.ID] = true
				log.Printf("network: the saved kakel %s has the host key of %d of your computers, and nothing tells which it is, so it stays saved here",
					oneLine(h.Name), len(match))
			}
		}
	}
	return order, to
}

// offerToMoveIn asks, once for each, to move this kakel's saved kakels
// that joined the network to their cards, all ticked. Nothing moves
// without the yes.
func (a *app) offerToMoveIn(served map[string]netmember.Served) {
	if a.opts.serve.on || a.book == nil || a.settings == nil || !a.netSynced1() || a.net.code != "" {
		return
	}
	order, to := a.movesIn(served)
	if a.moving.asked == nil {
		a.moving.asked = map[string]bool{}
	}
	order = slices.DeleteFunc(order, func(id machines.ID) bool { return a.moving.asked[string(id)] })
	if len(order) == 0 {
		return
	}
	var ticks []string
	for _, id := range order {
		a.moving.asked[string(id)] = true
		h, _ := a.book.LookupID(string(id))
		card := a.net.names[to[id]]
		if card == "" {
			card = a.netDeviceName(to[id])
		}
		if strings.EqualFold(card, h.Name) {
			ticks = append(ticks, fmt.Sprintf("Move %s to its card", h.Name))
		} else {
			ticks = append(ticks, fmt.Sprintf("Move %s to its card (it calls itself %s)", h.Name, card))
		}
	}
	ticked := make([]bool, len(ticks))
	for i := range ticked {
		ticked[i] = true
	}
	text := "These kakels you saved have joined " + netName(a.net.info) + ". Each one ticked moves to its card under Your computers, " +
		"keeping its name, its folder and its kept tunnels, and is reached through the network from then on: no code, no fingerprint. " +
		"A kakel connected now is connected again through the network."
	q := Ask{Title: "Move these kakels into your network?", Text: text, Ticks: ticks, Ticked: ticked, Yes: "Move Ticked", No: "Not Now",
		Icon: "arrow-right-left"}
	ctx := a.ctx
	go func() {
		ans, err := a.ask(ctx, q)
		if err != nil {
			return
		}
		var out moveInAnswer
		for i, yes := range ans.Answers {
			if yes == "yes" && i < len(order) {
				out.Moves = append(out.Moves, moveIn{Saved: order[i], Device: to[order[i]]})
			}
		}
		if len(out.Moves) == 0 {
			return
		}
		select {
		case a.events <- func() { a.handle(out) }:
		case <-ctx.Done():
		}
	}()
}

// takeMoveInAnswer moves each saved kakel the answer ticked.
func (a *app) takeMoveInAnswer(in moveInAnswer) {
	for _, mv := range in.Moves {
		a.moveKakelIn(mv)
	}
}

// moveWait is how long moving a connected kakel waits for its old
// connection to end.
const moveWait = 15 * time.Second

// moveKakelIn moves the saved kakel mv.Saved to the card of mv.Device.
// One connected now is disconnected first, and connected again through
// the network once it has moved, its tabs opened here as they are
// there.
func (a *app) moveKakelIn(mv moveIn) {
	h, ok := a.book.LookupID(string(mv.Saved))
	if !ok {
		return
	}
	m := a.machines.Get(mv.Saved)
	wasOn := m.Window != nil || m.Dialing != nil || a.rejoins[mv.Saved] != nil
	if !wasOn {
		if err := a.movedIn(h, mv.Device, false); err != nil {
			a.failed("Couldn't move "+h.Name+" into your network", capital(err.Error()))
		}
		return
	}
	log.Printf("network: disconnecting from %s, to connect to it again through the network", oneLine(h.Name))
	if err := a.disconnect(mv.Saved); err != nil {
		log.Printf("network: disconnect %s: %v", oneLine(h.Name), err)
	}
	until := time.Now().Add(moveWait)
	var wait func()
	wait = func() {
		m := a.machines.Get(mv.Saved)
		if m.Window != nil || m.Dialing != nil || a.rejoins[mv.Saved] != nil {
			if time.Now().After(until) {
				a.failed("Couldn't move "+h.Name+" into your network", "Its connection didn't end within "+moveWait.String()+". Disconnect it, and kakel offers to move it again.")
				delete(a.moving.asked, h.ID)
				return
			}
			time.AfterFunc(50*time.Millisecond, func() {
				select {
				case a.events <- wait:
				case <-a.ctx.Done():
				}
			})
			return
		}
		if err := a.movedIn(h, mv.Device, true); err != nil {
			a.failed("Couldn't move "+h.Name+" into your network", capital(err.Error()))
		}
	}
	wait()
}

// movedIn moves h, a saved kakel with nothing connected, to the card of
// device: its name goes in here.json, every reference to its ID moves
// to the card's, the panes of its old connection close and its machine
// pane shows the card, and it leaves servers.json. With reopen, a window
// opens on the card, its tabs as they are there.
func (a *app) movedIn(h remote.Host, device string, reopen bool) error {
	if a.book == nil || a.settings == nil {
		return errNoSettings
	}
	if a.net.roster == nil {
		return errNotInNetwork
	}
	if _, in := a.net.roster.Device(device); !in {
		return errors.New("that kakel is no longer in your network")
	}
	for _, o := range a.book.Own() {
		if o.Via == h.ID {
			return fmt.Errorf("%s is reached through %s: change how it is reached first", o.Name, h.Name)
		}
	}
	from, to := machines.ID(h.ID), machines.NetID(device)
	// The panes its old connection left, ended: the card opens its tabs
	// again.
	for _, p := range slices.Clone(a.st.Panes) {
		if p.Machine == from && p.Kind != KindMachine && p.Kind != KindLog {
			a.closePane(p.ID)
		}
	}
	a.netshReady()
	if a.netsh.here.Kakels == nil {
		a.netsh.here.Kakels = map[string]hereKakel{}
	}
	had, kept := a.netsh.here.Kakels[device]
	if had.Name == "" {
		// Forward agent may be kept for it already: keep that too.
		k := had
		k.Name = h.Name
		a.netsh.here.Kakels[device] = k
		if err := a.saveHere(); err != nil {
			a.netsh.here.Kakels[device] = had
			if !kept {
				delete(a.netsh.here.Kakels, device)
			}
			return fmt.Errorf("keep its name: %w", err)
		}
	}
	tunnels := 0
	for _, t := range a.settings.Tunnels() {
		if t.HostID == h.ID {
			tunnels++
		}
	}
	if err := a.settings.MoveMachineID(h.ID, string(to)); err != nil {
		return err
	}
	if err := a.book.RemoveID(h.ID); err != nil {
		if back := a.settings.MoveMachineID(string(to), h.ID); back != nil {
			err = errors.Join(err, fmt.Errorf("move what is kept for it back: %w", back))
		}
		a.reloadAfterMove()
		return fmt.Errorf("take it out of servers.json: %w", err)
	}
	for i, p := range a.st.Panes {
		if p.Machine == from {
			a.st.Panes[i].Machine = to
		}
	}
	// Its log goes with it.
	if lg := a.machines.Get(from).Log; lg != nil && a.machines.Get(to).Log == nil {
		a.machines.At(to).Log = lg
	}
	if a.startReconnect[from] {
		delete(a.startReconnect, from)
		a.startReconnect[to] = true
	}
	a.netKakels()
	a.reloadAfterMove()
	folder := folderPath(a.st.MachineFolders, a.st.MachineFolders.In[string(to)])
	where := "not in a folder"
	if len(folder) > 0 {
		where = "in " + strings.Join(folder, " › ")
	}
	log.Printf("network: moved the saved kakel %s to its card in %s (device %s): name kept, %s, %d kept tunnels",
		oneLine(h.Name), netName(a.net.info), device, where, tunnels)
	a.worked("Moved "+h.Name+" into your network", "It keeps its name, folder and kept tunnels, and is reached through the network now.", "")
	a.showNetwork()
	if reopen {
		if err := a.openKakel(device); err != nil {
			a.failed("Couldn't connect to "+h.Name+" through the network", capital(err.Error()))
		}
	}
	return nil
}

// kakelNameHere is the name this kakel keeps for the kakel of the
// network device, the one it had while saved here, or "".
func (a *app) kakelNameHere(device string) string {
	return a.netsh.here.Kakels[device].Name
}
