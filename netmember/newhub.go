package netmember

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/marrasen/kakel/internal/newfile"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// A new hub (review/network-from-nothing-plan.md, "A new hub, without the
// old one's keys"), from the kakels' side: finding one that shows a
// certificate the roster doesn't name (AskNewHubs), becoming it when the
// old one is gone (TakeOverHub) or still runs (MoveHub), and telling the
// old one (TellOldHubs).

// rosterOverlap is how many versions before the one held a kakel asks a
// new hub for, so that one that forked off is seen, not only one on top.
const rosterOverlap = 64

// ErrStrangeHub says a hub with the network's door key shows a
// certificate no roster vouches for.
//
// It learned which kakel called, as that one shows its device key, and the
// number of a roster version it holds. That is all.
var ErrStrangeHub = errors.New("a hub there shows a certificate that no roster of this network names: this kakel hung up. " +
	"The hub saw this kakel's key and about which roster version it holds, and got no roster, record or secret")

// mostLANAsked is how many addresses at home AskNewHubs calls besides the
// hubs' own.
const mostLANAsked = 32

// AskNewHubs calls the addresses of the network's hubs, any hub with the
// network's door key on this computer's LANs, and the laptops and desktops
// where they listen at home. Where a hub with another certificate than the
// roster's answers, it asks it for roster versions, and nothing more. They
// are taken only as they are from anybody (putRoster), and only when the
// newest names the certificate shown. A certificate of a laptop's or
// desktop's own device key is a hub that gathers: it is given this kakel's
// versions too. One of the recovery code's key is a new computer that recovers
// the network with the sheet: it is given this kakel's whole copy. It reports
// whether a newer roster was taken.
func (m *Member) AskNewHubs(ctx context.Context) (took bool, err error) {
	took, _, err = m.FindNewHub(ctx)
	return took, err
}

// FindNewHub is AskNewHubs, and says where the hub that gave the newer roster
// answered, "" where none did, or it isn't known.
func (m *Member) FindNewHub(ctx context.Context) (took bool, at string, err error) {
	before, err := m.Roster()
	if err != nil {
		return false, "", err
	}
	if len(before.DoorKey) != network.DoorKeySize {
		return false, "", nil
	}
	ats, ports := m.hubPlaces(before)
	var errs []error
	peeking, enough := context.WithCancel(ctx)
	defer enough()
	shown := peekAlso(peeking, relay.PeekHubs, ats, before.DoorKey, func() (found []string) {
		for _, port := range ports {
			at, err := relay.SearchAnyHub(peeking, port, before.DoorKey)
			if err != nil {
				// Nobody answered, or this computer is on no LAN.
				continue
			}
			for _, a := range at {
				found = append(found, a.String())
			}
		}
		return found
	})
	var seen [][]byte
	for {
		var h relay.HubShown
		var more bool
		// Others may use the copy while nobody answers.
		Aside(ctx, func() { h, more = <-shown })
		if !more {
			break
		}
		now, err := m.Roster()
		if err != nil {
			return false, "", err
		}
		if now.RelayByPin(h.Pin) != nil || slices.ContainsFunc(seen, func(p []byte) bool { return bytes.Equal(p, h.Pin) }) {
			continue
		}
		seen = append(seen, h.Pin)
		if err := m.askNewHub(ctx, now, h); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", h.At, err))
		}
		if now, err := m.Roster(); err == nil && !bytes.Equal(now.Hash(), before.Hash()) {
			// Taken: the others needn't answer. It is called where it
			// answered, as the roster may know only where it is from away.
			if rl := now.RelayByPin(h.Pin); rl != nil && atHome(h.At) && !slices.Contains(m.HubLAN(rl.Address), h.At) {
				m.SetHubLAN(rl.Address, append([]string{h.At}, m.HubLAN(rl.Address)...))
			}
			at = h.At
			break
		}
	}
	now, err := m.Roster()
	if err != nil {
		return false, "", err
	}
	return !bytes.Equal(now.Hash(), before.Hash()), at, errors.Join(errs...)
}

// hubPlaces are where a hub of r, or one that took its place, may answer:
// the hubs' own addresses, and the laptops and desktops where they listen
// at home, at the hubs' ports, as a new hub keeps the old one's. ports are
// those.
func (m *Member) hubPlaces(r *network.Roster) (ats []string, ports []int) {
	add := func(at string) {
		if !slices.Contains(ats, at) {
			ats = append(ats, at)
		}
	}
	for _, rl := range r.Relays {
		if rl.Hub == nil {
			continue
		}
		for _, at := range slices.Concat(m.HubAt(rl.Address), m.HubLAN(rl.Address), rl.HubAddrs()) {
			add(at)
		}
		if !slices.Contains(ports, rl.Hub.Port) {
			ports = append(ports, rl.Hub.Port)
		}
	}
	most := len(ats) + mostLANAsked
	lans := m.LANs()
	for _, d := range r.Devices {
		if d.Role != network.RoleAdmin || d.ID == m.Info.Device {
			continue
		}
		for _, at := range lans[d.ID] {
			host, _, err := net.SplitHostPort(at)
			if err != nil || !atHome(at) {
				continue
			}
			for _, port := range ports {
				if len(ats) < most {
					add(net.JoinHostPort(host, strconv.Itoa(port)))
				}
			}
		}
	}
	return ats, ports
}

// atHome reports whether at, host:port, is an address of a home network, or
// of this computer.
func atHome(at string) bool {
	a, err := netip.ParseAddrPort(at)
	if err != nil {
		return false
	}
	ip := a.Addr().Unmap()
	return ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLoopback()
}

// peekAlso is relay.PeekHubs of ats, and of what search finds beside it.
func peekAlso(ctx context.Context, peek func(context.Context, []string, []byte) <-chan relay.HubShown, ats []string, door []byte, search func() []string) <-chan relay.HubShown {
	out := make(chan relay.HubShown)
	pass := func(in <-chan relay.HubShown) {
		for h := range in {
			select {
			case out <- h:
			case <-ctx.Done():
			}
		}
	}
	var wg sync.WaitGroup
	wg.Go(func() { pass(peek(ctx, ats, door)) })
	wg.Go(func() {
		if found := search(); len(found) > 0 {
			pass(peek(ctx, found, door))
		}
	})
	go func() { wg.Wait(); close(out) }()
	return out
}

func (m *Member) askNewHub(ctx context.Context, r *network.Roster, h relay.HubShown) error {
	if r.IsRecoveryKey(h.Key) || m.spentKey(h.Key) {
		return m.handCopy(ctx, r, h)
	}
	ctx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	if d, in := r.DeviceByKey(h.Key); in && d.ID == m.Info.Device {
		// This kakel's own, gathering.
		return nil
	}
	c := h.Client(m.keys().Device, r.DoorKey)
	defer c.Close()
	after := r.Version - min(r.Version, rosterOverlap)
	var p relay.RosterPull
	var err error
	Aside(ctx, func() { p, err = c.Rosters(ctx, after) })
	if err != nil {
		return err
	}
	if d, in := r.DeviceByKey(h.Key); in && d.Role == network.RoleAdmin {
		// A kakel of this roster, about to become the hub: rosters are
		// swapped, as when two kakels meet, and nothing else.
		err := m.takeHanded(ctx, p.Rosters)
		mine, herr := m.Store.Rosters(after)
		if herr != nil {
			return herr
		}
		m.hubStarting(&h)
		return errors.Join(err, c.SwapRosters(ctx, mine))
	}
	if len(p.Rosters) == 0 {
		return ErrStrangeHub
	}
	last, err := openSigned(p.Rosters[len(p.Rosters)-1])
	if err != nil {
		return err
	}
	if last.Network != r.Network || last.RelayByPin(h.Pin) == nil {
		return ErrStrangeHub
	}
	return m.takeHanded(ctx, p.Rosters)
}

// hubStarting keeps h, found gathering or recovering, for HubStarted. Nil
// forgets it.
func (m *Member) hubStarting(h *relay.HubShown) {
	m.startingMu.Lock()
	defer m.startingMu.Unlock()
	m.starting = h
}

// HubStarted waits for the hub that AskNewHubs found gathering or recovering
// last to have its network, and reports whether it has. It shows its own
// certificate from then on, so each every only that is looked at: no copy is
// handed again, and this kakel's key isn't shown. It reports false at once
// with no such hub, and when ctx ends.
func (m *Member) HubStarted(ctx context.Context, every time.Duration) bool {
	m.startingMu.Lock()
	h := m.starting
	m.startingMu.Unlock()
	if h == nil {
		return false
	}
	defer m.hubStarting(nil)
	for sleepCtx(ctx, every) {
		r, err := m.Roster()
		if err != nil {
			return false
		}
		has := false
		for now := range relay.PeekHubs(ctx, []string{h.At}, r.DoorKey) {
			has = has || !bytes.Equal(now.Key, h.Key)
		}
		if has {
			return true
		}
	}
	return false
}

// HandRosters takes the versions another kakel handed this one's hub, as
// any from a kakel.
func (m *Member) HandRosters(ctx context.Context, rs []network.SignedRoster) error {
	if len(rs) > mostHandedOver {
		rs = rs[len(rs)-mostHandedOver:]
	}
	return m.takeHanded(ctx, rs)
}

// hubs a kakel says it is the hub of.
var (
	// ErrHubNotAdmin says a server's kakel was asked to become the hub.
	ErrHubNotAdmin = errors.New("only a laptop or desktop of the network can become its hub from here")
	// ErrIsHub says the kakel to remove runs the network's only hub.
	ErrIsHub = errors.New("that kakel is the network's hub: give the network another hub first, with Move the hub here or Make this computer the hub, and then remove it")
	// ErrNotMoved says the old hub never took the version that moves it.
	ErrNotMoved = errors.New("the old hub didn't take the change, so it is the hub still: try again")
)

// putHub puts the hub rl in place of old in next: the hub's count of
// moves goes up, and what phones open through old goes through rl.
func putHub(next *network.Roster, old string, rl network.Relay) error {
	i := slices.IndexFunc(next.Relays, func(x network.Relay) bool { return x.Address == old })
	if i < 0 {
		return errors.New("the roster doesn't name that hub any more: the network changed meanwhile")
	}
	was := next.Relays[i]
	h := *rl.Hub
	h.Hosts = slices.Clone(rl.Hub.Hosts)
	if was.Hub != nil {
		h.Moves = was.Hub.Moves + 1
	}
	rl.Hub, rl.Pin = &h, slices.Clone(rl.Pin)
	if was.WireGuard != nil && rl.WireGuard != nil {
		w := *rl.WireGuard
		w.Key = slices.Clone(w.Key)
		rl.WireGuard = &w
		for j := range next.PhoneAddrs {
			for k, v := range next.PhoneAddrs[j].Via {
				if bytes.Equal(v, was.WireGuard.Key) {
					next.PhoneAddrs[j].Via[k] = slices.Clone(w.Key)
				}
			}
		}
	}
	next.Relays[i] = rl
	// The same kakel's hub with a new certificate is plainly the hub the
	// user ticked to show kakel on the phones: it keeps its tick and its
	// address. A hub moved to another computer is another machine, which
	// nobody ticked, and starts unticked.
	if was.Hub != nil && was.Hub.Device != "" && was.Hub.Device == rl.Hub.Device {
		next.CarryKakelHub(was.Address, rl.Address)
	}
	return nil
}

// phoneHubMoved has new phone addresses start with rl where they started
// with old.
func (m *Member) phoneHubMoved(old, rl network.Relay) {
	set, ok := m.PhoneSettings()
	if !ok {
		return
	}
	changed := false
	if old.WireGuard != nil && rl.WireGuard != nil {
		for i, k := range set.Via {
			if bytes.Equal(k, old.WireGuard.Key) && !bytes.Equal(k, rl.WireGuard.Key) {
				set.Via[i], changed = slices.Clone(rl.WireGuard.Key), true
			}
		}
	}
	for i, a := range set.Relays {
		if a == old.Address {
			set.Relays[i], changed = rl.Address, true
		}
	}
	if !changed {
		return
	}
	if err := m.SetPhoneSettings(set); err != nil {
		log.Printf("network: new phone addresses still start with the old hub: %v; pick the hubs they start with again, in What your phones can open", err)
	}
}

// TakeOverHub is what becoming the hub takes when the old one is gone, or
// what taking a dead hub off takes.
type TakeOverHub struct {
	// Old is the address of the hub replaced, and Hub this kakel's, as
	// the roster will name it: its pin, port, hosts and WireGuard key. With
	// no Hub the old one goes with none in its place, which only another
	// relay of the network allows, and takes Code.
	Old string
	Hub network.Relay
	// Look is, for the code, the list its user was shown (UseSheet): that is
	// what is signed. Without one it is what this kakel holds now.
	Look *SheetLook
	// Admin is this kakel's admin key, and Code the recovery code, nil
	// when the user has no sheet: then each other kakel waits for a yes.
	Admin ed25519.PrivateKey
	Code  *network.RecoveryCode
	// Vault is, for the code, this kakel's vault key, and OldVaults those it had
	// before, when its secrets are open: it is let in to the synced secrets where
	// none of those who may open them stays. Without it that is ErrSecretsNobody,
	// unless Nobody says that its user goes on all the same (SheetUse).
	Vault     *ecdh.PrivateKey
	OldVaults []*ecdh.PrivateKey
	Nobody    bool
	// Lost, when set, is told what others did since the list was shown, and
	// Problems what went wrong after the change stood, a sentence each.
	Lost     *Lost
	Problems *[]string
}

// errNeedsCode says HealSplit, or taking a hub off, was given no code.
var errNeedsCode = errors.New("that takes the recovery code")

// TakeOverHub signs and keeps the roster version that makes this kakel
// the hub, with the recovery code when it is given, which is replaced: the
// new one is kept to show (NewCode) before anything else is. Nothing is
// sent: the hub here is given the roster after (relay.Found), and the
// others find it by the old one's addresses. Called again after it was
// cut short, it goes on: a roster that names this hub already is left.
//
// Where another kakel signed versions of its own meanwhile (Split), the
// version signed with the code goes where the two parted, so that it beats
// both sides there, and not on top of this kakel's alone (sheet.go).
func (m *Member) TakeOverHub(ctx context.Context, req TakeOverHub) error {
	if m.Info.Role != network.RoleAdmin || !m.Joined() {
		return ErrHubNotAdmin
	}
	r, err := m.Roster()
	if err != nil {
		return err
	}
	puts := len(req.Hub.Pin) > 0
	if puts && r.RelayByPin(req.Hub.Pin) != nil {
		m.settleRotation()
		m.dropDeadMove()
		return nil
	}
	old, named := network.Relay{}, false
	if i := slices.IndexFunc(r.Relays, func(x network.Relay) bool { return x.Address == req.Old }); i >= 0 {
		old, named = r.Relays[i], true
	}
	if req.Code != nil {
		look := SheetLook{}
		if req.Look != nil {
			look = *req.Look
			look.Rows = slices.Clone(look.Rows)
		} else if look, err = m.lookHeld(); err != nil {
			return err
		}
		if !puts {
			if !named {
				return nil
			}
			look.Drop(req.Old)
		}
		u := Unlocked{Admin: req.Admin, Vault: req.Vault, Old: req.OldVaults}
		out, err := m.UseSheet(ctx, SheetUse{Look: look, Code: *req.Code, Old: req.Old, Hub: req.Hub, Leaves: true,
			Admin: m.ownAdmin(req.Admin), IfNobody: m.ownVault(u), Vaults: u.vaults(), Nobody: req.Nobody})
		if err == nil && req.Lost != nil {
			*req.Lost = out.Lost
		}
		if err == nil && req.Problems != nil {
			*req.Problems = out.Problems
		}
		return err
	}
	if !puts {
		return errNeedsCode
	}
	if len(req.Admin) != ed25519.PrivateKeySize {
		return ErrNoSigner
	}
	// A relay that stays has the newest roster, and takes the change
	// first: the change of somebody else on it isn't lost. One that
	// doesn't answer is given it later.
	kept := slices.DeleteFunc(slices.Clone(r.Relays), func(x network.Relay) bool { return x.Address == req.Old })
	var c *relay.NetworkClient
	if len(kept) > 0 {
		if c, err = m.answeringOf(ctx, kept); err != nil {
			log.Printf("network: no other hub of the network answers, so it goes on from this kakel's roster: %v", err)
			c = nil
		} else {
			defer c.Close()
		}
		if r, err = m.Roster(); err != nil {
			return err
		}
	}
	if !r.IsAdminKey(req.Admin.Public().(ed25519.PublicKey)) {
		return errors.New("the admin key in your secrets is not one the roster names")
	}
	next := r.Next()
	if err := putHub(&next, req.Old, req.Hub); err != nil {
		return err
	}
	sr, _, err := network.Sign(next, req.Admin)
	if err != nil {
		return err
	}
	if c != nil {
		if _, err := c.PushRosters(ctx, relay.RosterPush{Base: r.Version, Rosters: []network.SignedRoster{sr}}); err != nil && !asksHolds(ctx, c, sr) {
			var ref *relay.NetRefusedError
			if errors.As(err, &ref) {
				return relayWords(err, m.relayAt(c.Addr, c.Pin))
			}
			log.Printf("network: the other hub doesn't hold the new roster yet, and is given it later: %v", err)
		}
	}
	// From here on this kakel is the hub.
	if err := m.Store.PutRoster(sr); err != nil {
		return err
	}
	m.dropDeadMove()
	m.phoneHubMoved(old, req.Hub)
	return nil
}

// FoundHub gives this kakel's hub srv the roster held, and the vouch: it
// serves from then on.
func (m *Member) FoundHub(srv *relay.NetworkServer) error {
	held, err := m.Store.Rosters(0)
	if err != nil {
		return err
	}
	var vouch *network.RecoveryVouch
	if v, ok, err := m.Store.Vouch(); err == nil && ok {
		vouch = &v
	}
	return srv.Found(held, vouch, m.keys().Device.Public().(ed25519.PublicKey))
}

// FillHub brings this kakel's own hub rl into step with its copy, and
// gives it the data keys for the others: the hub was given the roster
// alone.
func (m *Member) FillHub(ctx context.Context, rl network.Relay) error {
	c := m.ClientOf(rl)
	defer c.Close()
	if _, _, err := m.Sync(ctx, c, 0); err != nil {
		return err
	}
	_, err := m.MendKeysOn(ctx, c)
	return err
}

// movingFile keeps a move under way, from before the old hub is given the
// version that names this kakel until this one runs: a kakel that stops
// in between goes on from there.
const movingFile = "moving.json"

// moving is movingFile.
type moving struct {
	Roster network.SignedRoster `json:"roster"`
	Old    network.Relay        `json:"old"`
}

func (m *Member) readMoving() (moving, bool) {
	var mv moving
	b, err := os.ReadFile(filepath.Join(m.Dir, movingFile))
	if err != nil || json.Unmarshal(b, &mv) != nil {
		return mv, false
	}
	return mv, true
}

// MovingHub reports whether a move of the hub to this kakel is under way,
// cut short or not.
func (m *Member) MovingHub() bool { _, ok := m.readMoving(); return ok }

// MovingFrom is the hub a move under way moves from.
func (m *Member) MovingFrom() (network.Relay, bool) {
	mv, ok := m.readMoving()
	return mv.Old, ok
}

func (m *Member) dropMoving() {
	if err := newfile.Remove(filepath.Join(m.Dir, movingFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("network: forget the finished move of the hub: %v", err)
	}
}

// dropDeadMove forgets a move under way that can never be made any more:
// the old hub was replaced another way, as with the recovery sheet.
func (m *Member) dropDeadMove() bool {
	mv, ok := m.readMoving()
	if !ok || m.holdsRoster(mv.Roster) {
		return false
	}
	if r, err := m.Roster(); err != nil || r.RelayByPin(mv.Old.Pin) != nil {
		return false
	}
	log.Printf("network: the move of the hub that was under way is dropped: the network has another hub by now")
	m.dropMoving()
	return true
}

func (m *Member) keepMoving(mv moving) error {
	b, err := json.Marshal(mv)
	if err != nil {
		return err
	}
	return writeWhole(filepath.Join(m.Dir, movingFile), b)
}

// pushMove gives the old hub the version that moves it, and returns its
// yes. Tests swap it to cut the move off there.
var pushMove = (*relay.NetworkClient).MoveHub

// MoveHub moves the hub at the address old to this kakel, whose own hub
// is rl, not running yet; both are alive. The old hub takes the version
// that names rl, and says yes to it: the move stands then, and it takes no
// change from then on. GoOnMoving does the rest. The WireGuard key
// stays the one the phones know.
func (m *Member) MoveHub(ctx context.Context, admin ed25519.PrivateKey, old string, rl network.Relay) error {
	if m.Info.Role != network.RoleAdmin || !m.Joined() {
		return ErrHubNotAdmin
	}
	if len(admin) != ed25519.PrivateKeySize {
		return ErrNoSigner
	}
	r, err := m.Roster()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(r.Relays, func(x network.Relay) bool { return x.Address == old })
	if i < 0 {
		return errors.New("the roster doesn't name that hub any more")
	}
	was := r.Relays[i]
	c := m.ClientOf(was)
	defer c.Close()
	for try := 1; ; try++ {
		if _, _, err := m.Sync(ctx, c, 0); err != nil {
			if hubBusy(err) && try < removeTries && waitBusy(ctx, try) {
				continue
			}
			err = fmt.Errorf("couldn't sync with the hub first: %w", relayWords(err, was))
			switch {
			case tooOld(err):
				return &MoveRefusedError{Err: errHubTooOld, Old: true}
			case refusedMove(err):
				return &MoveRefusedError{Err: err}
			}
			return err
		}
		if r, err = m.Roster(); err != nil {
			return err
		}
		if !r.IsAdminKey(admin.Public().(ed25519.PublicKey)) {
			return errors.New("the admin key in your secrets is not one the roster names")
		}
		if now := r.RelayByPin(was.Pin); now != nil {
			was = *now
		}
		hub := rl
		if was.WireGuard != nil {
			w := *was.WireGuard
			w.Port = rl.Hub.Port
			hub.WireGuard = &w
		}
		next := r.Next()
		if err := putHub(&next, was.Address, hub); err != nil {
			return err
		}
		sr, _, err := network.Sign(next, admin)
		if err != nil {
			return err
		}
		mv := moving{Roster: sr, Old: was}
		if err := m.keepMoving(mv); err != nil {
			return fmt.Errorf("couldn't keep the move, so nothing changed: %w", err)
		}
		push := relay.RosterPush{Base: r.Version, Rosters: []network.SignedRoster{sr}}
		yes, err := pushMove(c, ctx, push)
		if err == nil {
			return m.tookMove(mv, yes)
		}
		took, known := askHolds(ctx, c, sr)
		var ref *relay.NetRefusedError
		var st *relay.NetStatusError
		refused := errors.As(err, &ref)
		switch {
		case took:
			// Its answer was lost: it says yes again.
			if yes, err = c.MoveHub(ctx, push); err == nil {
				return m.tookMove(mv, yes)
			}
		case known || refused:
			m.dropMoving()
			switch {
			case refused && ref.Conflict() && try < removeTries:
				continue
			case hubBusy(err) && try < removeTries && waitBusy(ctx, try):
				continue
			case errors.As(err, &st) && st.Status == 404:
				return &MoveRefusedError{Err: errHubTooOld, Old: true}
			case refusedMove(err):
				return &MoveRefusedError{Err: relayWords(err, was)}
			}
			return relayWords(err, was)
		}
		return fmt.Errorf("%w (%v)", ErrUnsure, relayWords(err, was))
	}
}

// MoveRefusedError says the old hub answered, and turned the move down: it
// said no, or, with Old, that it is too old to move. A hub that only doesn't
// answer in time, or says it is busy, is not this one: it may be slow.
type MoveRefusedError struct {
	Err error
	Old bool
}

func (e *MoveRefusedError) Error() string { return e.Err.Error() }
func (e *MoveRefusedError) Unwrap() error { return e.Err }

// errHubTooOld is what MoveHub says of a hub too old to know the door.
var errHubTooOld = errors.New("the hub runs an older kakel or kakel-relay, which can't move its place: update it first")

// moveBusyWait is the first wait before a hub that said it is busy is asked
// again; each try waits twice the one before. Tests shorten it.
var moveBusyWait = time.Second

// refusedMove reports whether the hub answered err with a true no: what
// kakel's own hub answers when it turns a move down, 403, or a 4xx that no
// kakel hub answers, as from a program that was changed. A 400 is a push out
// of step, a 409 a conflict that is tried again, 404 a hub too old (tooOld),
// 429 one asked too often, and a 5xx one busy or failing: none is a no.
func refusedMove(err error) bool {
	var ref *relay.NetRefusedError
	if !errors.As(err, &ref) || ref.Status < 400 || ref.Status >= 500 {
		return false
	}
	return ref.Status == http.StatusForbidden || !slices.Contains(kakelHubSays, ref.Status)
}

// kakelHubSays are the 4xx a kakel hub answers on any door.
var kakelHubSays = []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusMethodNotAllowed,
	http.StatusNotAcceptable, http.StatusProxyAuthRequired, http.StatusConflict, http.StatusGone, http.StatusLengthRequired,
	http.StatusRequestEntityTooLarge, http.StatusMisdirectedRequest, http.StatusUnprocessableEntity,
	http.StatusFailedDependency, http.StatusUpgradeRequired, http.StatusTooManyRequests}

// tooOld reports whether the hub answered err as one too old to know the door.
func tooOld(err error) bool {
	var st *relay.NetStatusError
	return errors.As(err, &st) && st.Status == http.StatusNotFound
}

// hubBusy reports whether the hub answered err as one busy, or failing for now:
// a 5xx, or "too often". It is asked again.
func hubBusy(err error) bool {
	var ref *relay.NetRefusedError
	var st *relay.NetStatusError
	switch {
	case errors.As(err, &ref):
		return ref.Status >= 500 || ref.Status == http.StatusTooManyRequests
	case errors.As(err, &st):
		return st.Status >= 500 || st.Status == http.StatusTooManyRequests
	}
	return false
}

// waitBusy waits before try+1 at a busy hub, and reports whether ctx lets it.
func waitBusy(ctx context.Context, try int) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(moveBusyWait << (try - 1)):
		return true
	}
}

// tookMove keeps the version that moves the hub here, which the old hub
// took, with its yes to it.
func (m *Member) tookMove(mv moving, yes *network.HubYes) error {
	if yes == nil {
		return errors.New("the old hub took the change, but didn't say yes to it")
	}
	mv.Roster.Yes = yes
	if err := m.keepMoving(mv); err != nil {
		return fmt.Errorf("the old hub took the change, but this kakel couldn't keep its yes: %w", err)
	}
	if err := m.Store.PutRoster(mv.Roster); err != nil && !errors.Is(err, network.ErrOlder) {
		return fmt.Errorf("the old hub took the change, but this kakel couldn't keep it: %w", err)
	}
	return nil
}

// Handed is what the old hub gave: its WireGuard private key, nil when it
// ran none or went away before it gave it.
type Handed struct {
	WireGuard []byte
	// Gone says the old hub went away with it: the phones need new codes.
	Gone bool
}

// handTries are the waits between the tries at an old hub that doesn't
// answer before this one goes on without it. Tests make them shorter.
var handTries = []time.Duration{0, 2 * time.Second, 5 * time.Second, 10 * time.Second, 20 * time.Second}

// GoOnMoving goes on with a move under way, up to where this kakel's hub
// can start: it finds out whether the old hub took the change, when that
// isn't known, reads the records the old one took last, and fetches its
// WireGuard key. ErrNotMoved says the old one never took it, and is the
// hub still. An old hub that went away right after it took the change
// doesn't hold this up: Gone says so.
func (m *Member) GoOnMoving(ctx context.Context) (Handed, error) {
	mv, ok := m.readMoving()
	if !ok {
		return Handed{}, ErrNotMoved
	}
	next, err := openSigned(mv.Roster)
	if err != nil {
		m.dropMoving()
		return Handed{}, ErrNotMoved
	}
	c := hubClient(mv.Old, m.keys().Device, next.DoorKey, append(m.HubAt(mv.Old.Address), m.HubLAN(mv.Old.Address)...), false, nil)
	defer c.Close()
	if m.dropDeadMove() {
		return Handed{}, ErrNotMoved
	}
	if !m.holdsRoster(mv.Roster) {
		took, known := askHolds(ctx, c, mv.Roster)
		switch {
		case took:
			yes, err := c.MoveHub(ctx, relay.RosterPush{Base: next.Version - 1, Rosters: []network.SignedRoster{mv.Roster}})
			if err != nil {
				return Handed{}, fmt.Errorf("%w: the old hub took it, but doesn't answer now", ErrUnsure)
			}
			if err := m.tookMove(mv, yes); err != nil {
				return Handed{}, err
			}
		case known:
			m.dropMoving()
			return Handed{}, ErrNotMoved
		default:
			return Handed{}, fmt.Errorf("%w: the old hub doesn't answer now", ErrUnsure)
		}
	}
	var last error
	for _, wait := range handTries {
		if !sleepCtx(ctx, wait) {
			return Handed{}, ctx.Err()
		}
		each, cancel := context.WithTimeout(ctx, answerWithin)
		last = m.readLast(each, c)
		var got relay.HubHanded
		if last == nil {
			got, last = c.HandedHub(each)
		}
		cancel()
		if last == nil {
			return Handed{WireGuard: got.WireGuard}, nil
		}
	}
	log.Printf("network: the old hub gave its place up, and went away before it handed over: %v", last)
	return Handed{Gone: true}, nil
}

// readLast takes the records an old hub holds, and sends it nothing: it
// takes no change any more.
func (m *Member) readLast(ctx context.Context, c *relay.NetworkClient) error {
	rep := SyncReport{Relay: c.Addr, Where: "the old hub"}
	s := &syncer{m: m, c: c, where: rep.Where, rep: &rep, relayHas: map[string]network.Sealed{}, relayHeads: map[string]uint64{},
		relayOwn: map[string]uint64{}, left: map[string]uint64{}, junk: map[string]network.Sealed{}, stale: map[string]bool{}}
	if err := s.load(); err != nil {
		return err
	}
	full := true
	_, err := s.pull(ctx, 0, &full)
	for _, p := range rep.Problems {
		log.Printf("network: %s", p)
	}
	return err
}

// holdsRoster reports whether the chain held has sr.
func (m *Member) holdsRoster(sr network.SignedRoster) bool {
	held, err := m.Store.Rosters(0)
	return err == nil && slices.ContainsFunc(held, func(h network.SignedRoster) bool { return bytes.Equal(h.Data, sr.Data) })
}

// MoveDone ends a move, as this kakel's hub runs: the old one is told it
// may stop, and delete what it held. One that doesn't answer hears it
// from TellOldHubs.
func (m *Member) MoveDone(ctx context.Context) error {
	mv, ok := m.readMoving()
	if !ok {
		return nil
	}
	c := hubClient(mv.Old, m.keys().Device, m.doorKey(), append(m.HubAt(mv.Old.Address), m.HubLAN(mv.Old.Address)...), false, nil)
	defer c.Close()
	err := c.HubMoved(ctx)
	if r, rerr := m.Roster(); rerr == nil {
		if next, oerr := openSigned(mv.Roster); oerr == nil {
			for _, rl := range network.NewHubs(&network.Roster{Relays: []network.Relay{mv.Old}}, next) {
				if now := r.RelayByPin(rl.Pin); now != nil && rl.Hub != nil && rl.Hub.Device == m.Info.Device {
					m.phoneHubMoved(mv.Old, *now)
				}
			}
		}
	}
	if err == nil {
		_ = m.changeHubs(func(k *hubsKept) bool { k.Told = append(k.Told, slices.Clone(mv.Old.Pin)); return true })
	}
	m.dropMoving()
	return err
}

// HubNames is what the rosters held say of the hub with pin: the newest
// names it as this kakel's, or an older one named it. One the newest calls
// another kakel's, or no hub, is not this one's any more.
func (m *Member) HubNames(pin []byte) (now, once bool) {
	hist, err := m.Store.History()
	if err != nil || len(hist) == 0 {
		return false, false
	}
	once = slices.ContainsFunc(hist, func(r *network.Roster) bool { return r.RelayByPin(pin) != nil })
	rl := hist[len(hist)-1].RelayByPin(pin)
	return rl != nil && rl.Hub != nil && rl.Hub.Device == m.Info.Device, once
}

// oldHub is a hub the roster named once, and the last version that did.
// One whose kakel a version the recovery code signed took out is told no
// more than up to that version, upto: it may be a thief's.
type oldHub struct {
	rl   network.Relay
	last uint64
	upto uint64
}

// oldHubs are the hubs whose kakel is in the network still, or that have
// none, or that a version the recovery code signed took out, and that the
// newest roster names no more, or that another kakel's side of a split
// names (Split): each may wake up, or go on, and think it is the hub, until
// it said it stands down. A hub taken over anyway with the sheet may have
// been healthy, and serves the old network until it is told.
func (m *Member) oldHubs() ([]oldHub, *network.Roster, error) {
	hist, err := m.Store.History()
	if err != nil || len(hist) == 0 {
		return nil, nil, err
	}
	kept := m.readHubs()
	now, told := hist[len(hist)-1], kept.Told
	var out []oldHub
	add := func(r *network.Roster, last uint64) {
		for _, rl := range r.Relays {
			upto := uint64(0)
			if rl.Hub == nil || rl.Hub.Device == m.Info.Device || now.RelayByPin(rl.Pin) != nil ||
				slices.ContainsFunc(told, func(p []byte) bool { return bytes.Equal(p, rl.Pin) }) ||
				slices.ContainsFunc(out, func(o oldHub) bool { return bytes.Equal(o.rl.Pin, rl.Pin) }) {
				continue
			}
			if rl.Hub.Device != "" {
				if _, in := now.Device(rl.Hub.Device); !in {
					i := slices.IndexFunc(kept.Removed, func(r removedHub) bool { return bytes.Equal(r.Pin, rl.Pin) })
					if i < 0 || !removedNow().Before(kept.Removed[i].Until) {
						continue
					}
					upto = kept.Removed[i].Upto
				}
			}
			out = append(out, oldHub{rl, last, upto})
		}
	}
	for _, r := range slices.Backward(hist) {
		add(r, r.Version)
	}
	if sp := kept.Split; sp != nil {
		for _, sd := range sp.Sides {
			for _, sr := range slices.Backward(sd.Theirs) {
				if r, err := openSigned(sr); err == nil {
					add(r, sd.Parent)
				}
			}
		}
	}
	return out, now, nil
}

// tellRemovedFor is how long a hub whose kakel this kakel took out of the
// network is told so, at most. removedNow is the clock; tests move it.
const tellRemovedFor = 7 * 24 * time.Hour

var removedNow = time.Now

// keepRemovedHubs notes the hubs of before whose kakel after, which this
// kakel signed, takes out of the network: this kakel tells them, for a while.
func (m *Member) keepRemovedHubs(before, after *network.Roster) {
	var gone []removedHub
	for _, rl := range before.Relays {
		if rl.Hub == nil || rl.Hub.Device == "" || rl.Hub.Device == m.Info.Device {
			continue
		}
		if _, in := after.Device(rl.Hub.Device); !in {
			gone = append(gone, removedHub{Pin: slices.Clone(rl.Pin), Upto: after.Version, Until: removedNow().Add(tellRemovedFor)})
		}
	}
	if len(gone) == 0 {
		return
	}
	if err := m.changeHubs(func(k *hubsKept) bool {
		for _, g := range gone {
			k.Removed = slices.DeleteFunc(k.Removed, func(r removedHub) bool { return bytes.Equal(r.Pin, g.Pin) })
			k.Removed = append(k.Removed, g)
		}
		return true
	}); err != nil {
		log.Printf("network: couldn't note the hub removed, to tell it: %v", err)
	}
}

// TellOldHubs calls the hubs the roster names no more, at the addresses
// they had and on the LAN, and hands each the versions it missed. It
// takes nothing from them. One that says it stands down is called no
// more. It returns how many still haven't said so.
func (m *Member) TellOldHubs(ctx context.Context) (left int, err error) {
	olds, now, err := m.oldHubs()
	if err != nil {
		return 0, err
	}
	var errs []error
	for _, o := range olds {
		stood, err := m.tellOldHub(ctx, now, o)
		switch {
		case err != nil:
			left++
			if !errors.Is(err, relay.ErrNoHubOnLAN) {
				errs = append(errs, err)
			}
		case !stood && o.upto > 0:
			// A hub taken out answered, and goes on: it is a thief's, or
			// broken. It is called no more.
			log.Printf("network: the hub at %s, taken out of the network, answers and goes on: it is told no more", o.rl.Where())
			if err := m.changeHubs(func(k *hubsKept) bool {
				k.Removed = slices.DeleteFunc(k.Removed, func(r removedHub) bool { return bytes.Equal(r.Pin, o.rl.Pin) })
				k.Told = append(k.Told, slices.Clone(o.rl.Pin))
				return true
			}); err != nil {
				errs = append(errs, err)
			}
		case !stood:
			left++
		default:
			log.Printf("network: the old hub at %s stands down", o.rl.Where())
			if err := m.changeHubs(func(k *hubsKept) bool { k.Told = append(k.Told, slices.Clone(o.rl.Pin)); return true }); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return left, errors.Join(errs...)
}

func (m *Member) tellOldHub(ctx context.Context, now *network.Roster, o oldHub) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	rs, err := m.Store.Rosters(o.last - min(o.last, rosterOverlap))
	if err != nil {
		return false, err
	}
	if o.upto > 0 {
		rs = slices.DeleteFunc(rs, func(sr network.SignedRoster) bool { n, err := sr.Version(); return err != nil || n > o.upto })
	}
	more := append(m.HubAt(o.rl.Address), m.HubLAN(o.rl.Address)...)
	if found, err := relay.SearchHub(ctx, o.rl.Hub.Port, now.DoorKey, o.rl.Pin); err == nil {
		for _, a := range found {
			more = append([]string{a.String()}, more...)
		}
	} else if len(more) == 0 && len(o.rl.Hub.Hosts) == 0 {
		return false, err
	}
	c := hubClient(o.rl, m.keys().Device, now.DoorKey, more, false, nil)
	defer c.Close()
	return c.TellHub(ctx, rs)
}
