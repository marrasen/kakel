package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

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
var ErrStrangeHub = errors.New("a hub there shows a certificate that no roster of this network names: this kakel hung up, and sent it nothing")

// AskNewHubs calls the addresses of the network's hubs, and where a hub
// with another certificate than the roster's answers, asks it for roster
// versions, and nothing more. They are taken only as they are from
// anybody (putRoster), and only when the newest names the certificate
// shown. A certificate of a laptop's or desktop's own device key is a
// hub that gathers: it is given this kakel's versions too. It reports
// whether a newer roster was taken.
func (m *Member) AskNewHubs(ctx context.Context) (took bool, err error) {
	before, err := m.Roster()
	if err != nil {
		return false, err
	}
	if len(before.DoorKey) != network.DoorKeySize {
		return false, nil
	}
	var ats []string
	for _, rl := range before.Relays {
		for _, at := range slices.Concat(m.HubAt(rl.Address), m.HubLAN(rl.Address), rl.HubAddrs()) {
			if rl.Hub != nil && !slices.Contains(ats, at) {
				ats = append(ats, at)
			}
		}
	}
	var errs []error
	peeking, enough := context.WithCancel(ctx)
	defer enough()
	shown := relay.PeekHubs(peeking, ats, before.DoorKey)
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
			return false, err
		}
		if now.RelayByPin(h.Pin) != nil {
			continue
		}
		if err := m.askNewHub(ctx, now, h); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", h.At, err))
		}
		if now, err := m.Roster(); err == nil && !bytes.Equal(now.Hash(), before.Hash()) {
			// Taken: the others needn't answer.
			break
		}
	}
	now, err := m.Roster()
	if err != nil {
		return false, err
	}
	return !bytes.Equal(now.Hash(), before.Hash()), errors.Join(errs...)
}

func (m *Member) askNewHub(ctx context.Context, r *network.Roster, h relay.HubShown) error {
	ctx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	if d, in := r.DeviceByKey(h.Key); in && d.ID == m.Info.Device {
		// This kakel's own, gathering.
		return nil
	}
	c := h.Client(m.Keys.Device, r.DoorKey)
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
		log.Printf("network: new phone addresses still start with the old hub: %v; pick the relays they start with again, in Phone addresses", err)
	}
}

// TakeOverHub is what becoming the hub takes when the old one is gone.
type TakeOverHub struct {
	// Old is the address of the hub replaced, and Hub this kakel's, as
	// the roster will name it: its pin, port, hosts and WireGuard key.
	Old string
	Hub network.Relay
	// Admin is this kakel's admin key, and Code the recovery code, nil
	// when the user has no sheet: then each other kakel waits for a yes.
	Admin ed25519.PrivateKey
	Code  *network.RecoveryCode
}

// TakeOverHub signs and keeps the roster version that makes this kakel
// the hub, with the recovery code when it is given, which is replaced: the
// new one is kept to show (NewCode) before anything else is. Nothing is
// sent: the hub here is given the roster after (relay.Found), and the
// others find it by the old one's addresses. Called again after it was
// cut short, it goes on: a roster that names this hub already is left.
func (m *Member) TakeOverHub(ctx context.Context, req TakeOverHub) error {
	if m.Info.Role != network.RoleAdmin || !m.Joined() {
		return ErrHubNotAdmin
	}
	signer := req.Admin
	if req.Code != nil {
		signer = req.Code.AdminKey()
	}
	if len(signer) != ed25519.PrivateKeySize {
		return ErrNoSigner
	}
	r, err := m.Roster()
	if err != nil {
		return err
	}
	if r.RelayByPin(req.Hub.Pin) != nil {
		m.settleRotation()
		return nil
	}
	// A relay that stays has the newest roster, and takes the change
	// first: the change of somebody else on it isn't lost. One that
	// doesn't answer is given it later.
	kept := slices.DeleteFunc(slices.Clone(r.Relays), func(x network.Relay) bool { return x.Address == req.Old })
	var c *relay.NetworkClient
	if len(kept) > 0 {
		if c, err = m.answeringOf(ctx, kept); err != nil {
			log.Printf("network: no other relay of the network answers, so the new hub starts on this kakel's roster: %v", err)
			c = nil
		} else {
			defer c.Close()
		}
		if r, err = m.Roster(); err != nil {
			return err
		}
	}
	if !r.IsAdminKey(signer.Public().(ed25519.PublicKey)) {
		if req.Code != nil {
			return errors.New("that recovery code is not this network's, or was replaced by a newer one")
		}
		return errors.New("the admin key in your secrets is not one the roster names")
	}
	next := r.Next()
	i := slices.IndexFunc(r.Relays, func(x network.Relay) bool { return x.Address == req.Old })
	if err := putHub(&next, req.Old, req.Hub); err != nil {
		return err
	}
	old := r.Relays[i]
	var fresh network.RecoveryCode
	if req.Code != nil {
		if fresh, err = network.NewRecoveryCode(); err != nil {
			return err
		}
		next.RecoveryKey = fresh.AdminKey().Public().(ed25519.PublicKey)
		next.RecoveryBoxKey = fresh.BoxKey().PublicKey().Bytes()
	} else if c != nil {
		// A hub that stays may say yes in the old one's place. One that
		// can't leaves it to the users.
		if hc, err := c.MoveHub(ctx, relay.HubMove{Prev: r.Hash(), Pins: next.Pins()}); err == nil {
			next.HubConsent = hc
		} else {
			log.Printf("network: the other relay didn't say yes to the new hub, so each kakel asks: %v", err)
		}
	}
	sr, after, err := network.Sign(next, signer)
	if err != nil {
		return err
	}
	push := relay.RosterPush{Base: r.Version, Rosters: []network.SignedRoster{sr}}
	if req.Code != nil {
		key, err := m.dataKey(r)
		if err != nil {
			return err
		}
		wrapped, err := network.WrapForAll(after, key)
		if err != nil {
			return err
		}
		vouch, err := fresh.Vouch(after)
		if err != nil {
			return err
		}
		push.Vouch = &network.RecoveryVouch{Version: after.Version, Sig: vouch}
		// The new code is kept before the roster that needs it: a kakel
		// that stops in between still has it to show.
		if err := m.saveRotation(rotation{Roster: sr, Keys: relay.KeysOf(after.Epoch, wrapped), Code: fresh.String()}); err != nil {
			return fmt.Errorf("couldn't keep the new recovery code, so nothing changed: %w", err)
		}
	}
	if c != nil {
		if _, err := c.PushRosters(ctx, push); err != nil && !asksHolds(ctx, c, sr) {
			var ref *relay.NetRefusedError
			if errors.As(err, &ref) {
				m.dropRotation()
				return relayWords(err, m.relayAt(c.Addr, c.Pin))
			}
			log.Printf("network: the other relay doesn't hold the new hub yet, and is given it later: %v", err)
		}
	}
	// From here on this kakel is the hub.
	if err := m.Store.PutRoster(sr); err != nil {
		return err
	}
	if push.Vouch != nil {
		if err := m.Store.PutVouch(push.Vouch.Version, push.Vouch.Sig); err != nil {
			log.Printf("network: couldn't keep the new recovery code's vouch: %v", err)
		}
		m.settleRotation()
	}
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
	return srv.Found(held, vouch, m.Keys.Device.Public().(ed25519.PublicKey))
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
	if err := os.Remove(filepath.Join(m.Dir, movingFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("network: forget the finished move of the hub: %v", err)
	}
}

// pushMove gives the old hub the version that moves it. Tests swap it to
// cut the move off there.
var pushMove = (*relay.NetworkClient).PushRosters

// MoveHub moves the hub at the address old to this kakel, whose own hub
// is rl, not running yet; both are alive. The old hub says yes to the
// version that names rl, and once it takes it, the move stands: it takes
// no change from then on. GoOnMoving does the rest. The WireGuard key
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
			return fmt.Errorf("couldn't sync with the hub first: %w", relayWords(err, was))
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
		next.HubConsent, err = c.MoveHub(ctx, relay.HubMove{Prev: r.Hash(), Pins: next.Pins()})
		if err != nil {
			var st *relay.NetStatusError
			var ref *relay.NetRefusedError
			switch {
			case errors.As(err, &st) && st.Status == 404:
				return errors.New("the hub runs an older kakel or kakel-relay, which can't move its place: update it first")
			case errors.As(err, &ref) && ref.Conflict() && try < removeTries:
				continue
			}
			return relayWords(err, was)
		}
		sr, _, err := network.Sign(next, admin)
		if err != nil {
			return err
		}
		b, err := json.Marshal(moving{Roster: sr, Old: was})
		if err != nil {
			return err
		}
		if err := writeWhole(filepath.Join(m.Dir, movingFile), b); err != nil {
			return fmt.Errorf("couldn't keep the move, so nothing changed: %w", err)
		}
		_, err = pushMove(c, ctx, relay.RosterPush{Base: r.Version, Rosters: []network.SignedRoster{sr}})
		if err == nil {
			return m.tookMove()
		}
		took, known := askHolds(ctx, c, sr)
		var ref *relay.NetRefusedError
		switch {
		case took:
			return m.tookMove()
		case known || errors.As(err, &ref):
			m.dropMoving()
			if errors.As(err, &ref) && ref.Conflict() && try < removeTries {
				continue
			}
			return relayWords(err, was)
		}
		return fmt.Errorf("%w (%v)", ErrUnsure, relayWords(err, was))
	}
}

// tookMove keeps the version that moves the hub here, which the old hub
// took.
func (m *Member) tookMove() error {
	mv, ok := m.readMoving()
	if !ok {
		return ErrNotMoved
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
	c := hubClient(mv.Old, m.Keys.Device, next.DoorKey, append(m.HubAt(mv.Old.Address), m.HubLAN(mv.Old.Address)...), false, nil)
	defer c.Close()
	if !m.holdsRoster(mv.Roster) {
		took, known := askHolds(ctx, c, mv.Roster)
		switch {
		case took:
			if err := m.tookMove(); err != nil {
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
	c := hubClient(mv.Old, m.Keys.Device, m.doorKey(), append(m.HubAt(mv.Old.Address), m.HubLAN(mv.Old.Address)...), false, nil)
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

// HubNames is what the rosters held say of the hub with pin: it is named
// by the newest, or it was by an older one and is no more.
func (m *Member) HubNames(pin []byte) (now, once bool) {
	hist, err := m.Store.History()
	if err != nil || len(hist) == 0 {
		return false, false
	}
	once = slices.ContainsFunc(hist, func(r *network.Roster) bool { return r.RelayByPin(pin) != nil })
	return hist[len(hist)-1].RelayByPin(pin) != nil, once
}

// oldHub is a hub the roster named once, and the last version that did.
type oldHub struct {
	rl   network.Relay
	last uint64
}

// oldHubs are the hubs whose kakel is in the network still, or that have
// none, and that the newest roster names no more: each may wake up and
// think it is the hub, until it said it stands down.
func (m *Member) oldHubs() ([]oldHub, *network.Roster, error) {
	hist, err := m.Store.History()
	if err != nil || len(hist) == 0 {
		return nil, nil, err
	}
	now, told := hist[len(hist)-1], m.readHubs().Told
	var out []oldHub
	for _, r := range slices.Backward(hist) {
		for _, rl := range r.Relays {
			if rl.Hub == nil || rl.Hub.Device == m.Info.Device || now.RelayByPin(rl.Pin) != nil ||
				slices.ContainsFunc(told, func(p []byte) bool { return bytes.Equal(p, rl.Pin) }) ||
				slices.ContainsFunc(out, func(o oldHub) bool { return bytes.Equal(o.rl.Pin, rl.Pin) }) {
				continue
			}
			if rl.Hub.Device != "" {
				if _, in := now.Device(rl.Hub.Device); !in {
					continue
				}
			}
			out = append(out, oldHub{rl, r.Version})
		}
	}
	return out, now, nil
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
	more := append(m.HubAt(o.rl.Address), m.HubLAN(o.rl.Address)...)
	if found, err := relay.SearchHub(ctx, o.rl.Hub.Port, now.DoorKey, o.rl.Pin); err == nil {
		for _, a := range found {
			more = append([]string{a.String()}, more...)
		}
	} else if len(more) == 0 && len(o.rl.Hub.Hosts) == 0 {
		return false, err
	}
	c := hubClient(o.rl, m.Keys.Device, now.DoorKey, more, false, nil)
	defer c.Close()
	return c.TellHub(ctx, rs)
}
