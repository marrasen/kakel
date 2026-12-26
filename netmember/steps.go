package netmember

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// CreateRequest is what making a network takes.
type CreateRequest struct {
	// Name is what the network is called, as "Home".
	Name string
	// DeviceName is what this kakel is called in it.
	DeviceName string
	// Relay is the network relay's address and certificate pin, as it
	// printed them.
	Relay network.Relay
	// Claim is the claim token the new relay printed.
	Claim string
	// Door is the relay's door key, when Relay has a hub: it becomes the
	// network's. LAN are where the hub answers at home, from its claim
	// line, tried beside the hub's public hosts.
	Door []byte
	LAN  []string
	// Here says this kakel runs the hub itself: the roster names it as
	// the hub's kakel (network.Hub.Device). At are more addresses it is
	// reached at from this computer alone, as on loopback: tried, and
	// never put in an invite.
	Here bool
	At   []string
	// HubKakel is the kakel that runs the hub, from the hub's line
	// (relay.HubLine), when another kakel runs it, as kakel -serve -hub
	// does: the roster names it as a server, and as the hub's kakel.
	HubKakel *network.Device
	// Admin is this kakel's admin key, kept in the secrets vault, and
	// AdminItem the vault item holding it.
	Admin     ed25519.PrivateKey
	AdminItem string
}

// Create makes a network with this kakel as its first admin: the first
// roster, this kakel's keys, the data key wrapped for it and for the
// recovery code, and the code. It keeps the roster, the code's vouch
// and the keys on the relay (the claim token lets it in the first time)
// and in the local copy. Nothing is left on disk when the relay refuses.
//
// Once the relay takes the first roster, the network is never let go:
// the relay is claimed, and only this kakel and the code can use it. A
// key push that fails then is made good later (MendKeys). Should this
// kakel fail to keep its copy after that, Create still returns the code
// with its error, for the caller to show: it is the way back in.
//
// The code is kept, sealed as the device keys are, until its user says that they
// have it on paper (NewCode, ForgetNewCode): kakel may close before they saw it.
func Create(ctx context.Context, root string, req CreateRequest) (*Member, network.RecoveryCode, error) {
	var none network.RecoveryCode
	if len(req.Admin) != ed25519.PrivateKeySize {
		return nil, none, errors.New("an admin key is needed to make a network")
	}
	keys, err := NewKeys()
	if err != nil {
		return nil, none, err
	}
	code, err := network.NewRecoveryCode()
	if err != nil {
		return nil, none, err
	}
	dk, err := network.NewDataKey()
	if err != nil {
		return nil, none, err
	}
	dev := keys.Line(network.RoleAdmin)
	dev.Admin = req.Admin.Public().(ed25519.PublicKey)
	r := network.Roster{
		Format:         network.Format,
		Network:        network.NewID(),
		Version:        1,
		Devices:        []network.Device{dev},
		Admins:         []ed25519.PublicKey{req.Admin.Public().(ed25519.PublicKey)},
		RecoveryKey:    code.AdminKey().Public().(ed25519.PublicKey),
		RecoveryBoxKey: code.BoxKey().PublicKey().Bytes(),
		Epoch:          1,
		KeyCheck:       dk.Check(),
		Relays:         []network.Relay{req.Relay},
	}
	if req.Relay.Hub != nil {
		if len(req.Door) != network.DoorKeySize {
			return nil, none, errors.New("a hub needs its door key: paste the hub's claim line whole")
		}
		r.DoorKey = slices.Clone(req.Door)
		if req.Here || req.HubKakel != nil {
			h := *req.Relay.Hub
			h.Hosts = slices.Clone(h.Hosts)
			h.Device = dev.ID
			if req.HubKakel != nil {
				if req.HubKakel.ID == dev.ID || req.HubKakel.Role != network.RoleServer {
					return nil, none, errors.New("the hub's line names no kakel of its own: print it again with kakel -hub-claim")
				}
				h.Device = req.HubKakel.ID
				r.Devices = append(r.Devices, *req.HubKakel)
			}
			r.Relays[0].Hub = &h
		}
	} else if req.HubKakel != nil {
		return nil, none, errors.New("a hub's kakel goes with a hub")
	}
	sr, ro, err := network.Sign(r, req.Admin)
	if err != nil {
		return nil, none, err
	}
	vouch, err := code.Vouch(ro)
	if err != nil {
		return nil, none, err
	}
	wrapped, err := network.WrapForAll(ro, dk)
	if err != nil {
		return nil, none, err
	}
	m, err := start(root, Info{Network: ro.Network, Name: req.Name, Device: dev.ID, DeviceName: req.DeviceName,
		Role: network.RoleAdmin, AdminItem: req.AdminItem}, keys)
	if err != nil {
		return nil, none, err
	}
	fail := func(err error) (*Member, network.RecoveryCode, error) {
		m.abandon()
		return nil, none, err
	}
	if err := m.Store.StartRoster(sr, ro); err != nil {
		return fail(err)
	}
	if err := m.Store.PutVouch(ro.Version, vouch); err != nil {
		return fail(err)
	}
	if err := m.Store.PutWrappedKey(ro, wrapped.Devices[dev.ID], keys.Box); err != nil {
		return fail(err)
	}
	if err := m.keepCode(code.String()); err != nil {
		return fail(fmt.Errorf("couldn't keep the recovery code until you have it on paper: %w", err))
	}
	m.SetHubLAN(req.Relay.Address, req.LAN)
	if len(req.At) > 0 {
		m.SetHubAt(req.Relay.Address, req.At)
	}
	words := relayWords
	if req.HubKakel != nil {
		words = hubLineWords
	}
	c := m.clientAs(r.Relays[0], keys.Device)
	defer c.Close()
	// Reach the relay first: a wrong fingerprint or a relay that isn't
	// there fails here, before anything is sent, and the network goes.
	if _, err := c.Rosters(ctx, 0); err != nil {
		return fail(words(err, req.Relay))
	}
	if _, err := pushFirst(c, ctx, relay.RosterPush{Rosters: []network.SignedRoster{sr},
		Vouch: &network.RecoveryVouch{Version: ro.Version, Sig: vouch}, Claim: req.Claim}); err != nil {
		// The push may have landed with its answer lost, or the user
		// cancelled while it was on its way. Ask again on a context of
		// its own. Only a relay that answers, and doesn't hold this
		// roster, lets the network go: once it took the roster its
		// claim is spent, and throwing the copy away would leave the
		// relay claimed by nobody.
		askCtx, cancel := context.WithTimeout(context.Background(), holdsWithin)
		took, known := holdsKnown(askCtx, c, sr)
		cancel()
		switch {
		case known && !took:
			return fail(words(err, req.Relay))
		case !known:
			if serr := m.settle(); serr != nil {
				return nil, code, fmt.Errorf("couldn't tell whether the hub took the network (%w), and this kakel couldn't keep its copy (%v). "+
					"Keep the recovery code: recover the network with it", err, serr)
			}
			return m, code, fmt.Errorf("couldn't tell whether the hub at %s took the network: %w. "+
				"This kakel kept it; keep the recovery code too", req.Relay.Where(), err)
		}
	}
	// The relay is this network's now. A failed key push is sent again
	// by MendKeys on the next refresh.
	_ = putKeys(ctx, c, relay.KeysOf(ro.Epoch, wrapped))
	if err := m.settle(); err != nil {
		return nil, code, fmt.Errorf("the hub holds the network, but this kakel couldn't keep its copy (%w). "+
			"Keep the recovery code: recover the network with it", err)
	}
	// Its name goes to the others when it can; it is said again later.
	_ = m.PushName(ctx)
	return m, code, nil
}

// relayWords says a relay's refusal as a person reads it.
func relayWords(err error, rl network.Relay) error {
	var ref *relay.NetRefusedError
	if errors.As(err, &ref) {
		return fmt.Errorf("the hub at %s said no: %s", rl.Where(), ref.Why)
	}
	if rl.Hub != nil {
		return fmt.Errorf("couldn't reach the hub at %s with the fingerprint %s. Check its address, and the fingerprint it printed: %w",
			rl.Where(), relay.Fingerprint(rl.Pin), err)
	}
	return fmt.Errorf("couldn't reach a hub at %s with the fingerprint %s. Check the address, and the fingerprint the hub printed: %w",
		rl.Where(), relay.Fingerprint(rl.Pin), err)
}

// Invited is an invite this kakel made, open on the relay.
type Invited struct {
	Invite network.Invite
	// Link is the invite as a kakel://network link, the one line to
	// hand the other kakel.
	Link string
	// Made is when it was made.
	Made time.Time
}

// Invite makes a one-use invite for a kakel of role, good for
// InviteLasts, and opens it on the relay.
func (m *Member) Invite(ctx context.Context, role network.Role, now time.Time) (Invited, error) {
	if m.Info.Role != network.RoleAdmin {
		return Invited{}, ErrNotAdmin
	}
	// Made on the newest roster, so the kakel joining trusts that one.
	c, err := m.answering(ctx)
	if err != nil {
		return Invited{}, err
	}
	c.Close()
	r, err := m.Roster()
	if err != nil {
		return Invited{}, err
	}
	inv, err := network.NewInvite(r, role, InviteLasts, now)
	if err != nil {
		return Invited{}, err
	}
	// Where the hubs answer at home, which the roster never holds: a
	// kakel joining there reaches them at once.
	for _, rl := range r.Relays {
		if lan := m.HubLAN(rl.Address); rl.Hub != nil && len(lan) > 0 && len(inv.HubLAN) < network.MostHubHosts {
			inv.HubLAN = append(inv.HubLAN, network.HubLAN{Relay: rl.Address, Addrs: lan})
		}
	}
	if err := m.Store.AddInvite(inv); err != nil {
		return Invited{}, err
	}
	// Open on every relay that answers: the kakel joining tries them
	// in the roster's order, as the invite lists them.
	key := inv.EnrolKey().Public().(ed25519.PublicKey)
	if err := m.eachRelay(ctx, answerWithin, func(ctx context.Context, c *relay.NetworkClient) error {
		return c.OpenInvite(ctx, key, time.Unix(inv.Expires, 0))
	}); err != nil {
		return Invited{}, err
	}
	return Invited{Invite: inv, Link: relay.NetworkLink{Invite: inv.String(), Name: m.Info.Name}.String(), Made: now}, nil
}

// OpenInvites are the invites made before kakel was closed that nobody has answered
// and that are good still, the one made last first. asked says which of them a kakel
// has asked with: its question comes again (Asked).
func (m *Member) OpenInvites(now time.Time) (invites []Invited, asked map[string]bool, err error) {
	held, err := m.Store.Invites(now)
	asked = map[string]bool{}
	for _, h := range held {
		invites = append(invites, Invited{Invite: h.Invite, Link: relay.NetworkLink{Invite: h.String(), Name: m.Info.Name}.String(),
			Made: time.Unix(h.Expires, 0).Add(-InviteLasts)})
		asked[h.ID()] = h.Used
	}
	slices.SortFunc(invites, func(x, y Invited) int { return y.Made.Compare(x.Made) })
	return invites, asked, err
}

// CloseInvite closes an invite on the relay: its key is let in no more. What this
// kakel kept of it goes first, with its secret, also while no relay answers.
func (m *Member) CloseInvite(ctx context.Context, id string) error {
	if err := m.Store.ForgetInvite(id); err != nil {
		log.Printf("network: %v", err)
	}
	return m.eachRelay(ctx, answerWithin, func(ctx context.Context, c *relay.NetworkClient) error {
		return c.CloseInvite(ctx, id)
	})
}

// Enrolment fetches the enrolment sent for the invite id and opens it,
// which uses the invite up. It is false while none has been sent.
func (m *Member) Enrolment(ctx context.Context, id string, now time.Time) (network.Enrolment, bool, error) {
	e, sealed, err := m.enrolment(ctx, id, now)
	return e, err == nil && sealed != nil, err
}

// enrolment is Enrolment with what was sent, nil while nothing has been.
func (m *Member) enrolment(ctx context.Context, id string, now time.Time) (network.Enrolment, []byte, error) {
	sealed, err := m.sealedFor(ctx, id)
	if err != nil {
		// Also where it is held here: only a relay that knows the invite can say
		// later that the other computer cancelled.
		return network.Enrolment{}, nil, err
	}
	// Asked about before kakel was closed, it is asked about again, also where the
	// relay started anew and has only just been told of the invite.
	if e, was, again := m.Store.EnrolAgain(id, now); again == nil {
		return e, was, nil
	}
	if sealed == nil {
		return network.Enrolment{}, nil, nil
	}
	e, err := m.Store.Enrol(id, sealed, now)
	if err != nil {
		return network.Enrolment{}, nil, err
	}
	return e, sealed, nil
}

// sealedFor is what a kakel sent for the invite id, nil while nothing has
// been. With ErrWithdrawn it took it back. A relay keeps open invites in memory
// alone: one that started anew is told of this one again.
func (m *Member) sealedFor(ctx context.Context, id string) ([]byte, error) {
	// The kakel joining sent it to the first relay that answered it:
	// any of them.
	var sealed []byte
	back := false
	err := m.eachRelay(ctx, answerWithin, func(ctx context.Context, c *relay.NetworkClient) error {
		if len(sealed) > 0 {
			return nil
		}
		got, err := c.Enrolment(ctx, id)
		if len(got) > 0 {
			sealed = got
		}
		back = back || relay.AnsweredStatus(err) == http.StatusGone
		if relay.AnsweredStatus(err) == http.StatusNotFound {
			return m.openAgain(ctx, c, id, err)
		}
		if err == nil && len(got) == 0 {
			return m.useAgain(ctx, c, id)
		}
		return err
	})
	if back {
		return nil, ErrWithdrawn
	}
	if len(sealed) > 0 {
		return sealed, nil
	}
	return nil, err
}

// openAgain tells the relay of c, which doesn't know the invite id, of it once more,
// while nobody has answered it. unknown is returned for one that isn't held.
func (m *Member) openAgain(ctx context.Context, c *relay.NetworkClient, id string, unknown error) error {
	now := time.Now()
	inv, err := m.Store.Invite(id, now)
	if errors.Is(err, network.ErrInviteUsed) {
		inv, err = m.Store.UsedInvite(id, now)
	}
	if err != nil {
		return unknown
	}
	if err := c.OpenInvite(ctx, inv.EnrolKey().Public().(ed25519.PublicKey), time.Unix(inv.Expires, 0)); err != nil {
		return err
	}
	return m.useAgain(ctx, c, id)
}

// useAgain gives the relay of c, where nothing came for the invite id, what came for it
// before, when something did. Used here, it is used there too then. Else it would let
// somebody send another join, whose words this kakel never asks about.
func (m *Member) useAgain(ctx context.Context, c *relay.NetworkClient, id string) error {
	now := time.Now()
	inv, err := m.Store.UsedInvite(id, now)
	if err != nil {
		return nil
	}
	_, was, err := m.Store.EnrolAgain(id, now)
	if err != nil {
		return nil
	}
	ic := m.clientAs(m.relayAt(c.Addr, c.Pin), inv.EnrolKey())
	defer ic.Close()
	if err := ic.SendEnrolment(ctx, id, was); err != nil && relay.AnsweredStatus(err) != http.StatusConflict {
		return err
	}
	return nil
}

// beforeApprovePush, when a test sets it, runs between signing an
// approval and pushing it, to let another admin be first.
var beforeApprovePush func()

// approveTries is how many times Approve signs again when another admin
// changed the roster at the same moment.
const approveTries = 4

// Approve adds the kakel that sent e to the roster, signed with admin,
// this kakel's admin key, and an admin's own admin key to the roster's
// admins; it wraps the data key for it, and closes its invite. It is
// only ever called after the user picked the words that the other shows, or
// compared fingerprints.
//
// When another admin pushed a version first, it fetches that one and
// signs again on top of it, a few times. When the relay doesn't take
// the key, the kakel is in the roster all the same: the key goes on the
// next refresh (MendKeys).
func (m *Member) Approve(ctx context.Context, e network.Enrolment, admin ed25519.PrivateKey) error {
	return m.approve(ctx, e, admin, nil)
}

// approve is Approve, with more to do to the version that lets it in, nil for
// nothing. What more refuses isn't signed.
func (m *Member) approve(ctx context.Context, e network.Enrolment, admin ed25519.PrivateKey, more func(next *network.Roster) error) error {
	m.knowVaultKey(e)
	// The first relay in the roster's order that answers takes the
	// change; the others are given it by every kakel's next sync.
	c, err := m.answering(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	var nr *network.Roster
	for try := 1; ; try++ {
		var sr network.SignedRoster
		var r *network.Roster
		sr, r, nr, err = m.signApproval(ctx, c, e, admin, more)
		if err != nil {
			return err
		}
		if nr == nil {
			// In the roster already, as it should be.
			nr = r
			break
		}
		if beforeApprovePush != nil {
			beforeApprovePush()
		}
		_, err = c.PushRosters(ctx, relay.RosterPush{Base: r.Version, Rosters: []network.SignedRoster{sr}})
		if err == nil || holds(ctx, c, sr) {
			if err := m.Store.PutRoster(sr); err != nil {
				return err
			}
			break
		}
		var ref *relay.NetRefusedError
		if !errors.As(err, &ref) || !ref.Conflict() || try >= approveTries {
			return relayWords(err, m.relayAt(c.Addr, c.Pin))
		}
		// Another admin was first: sign again on top of its version.
	}
	if d, ok := nr.Device(e.Device.ID); ok && !network.ReadsData(d) {
		// A role this kakel doesn't know reads no data: no key for it.
		m.spread(ctx, c.Addr, false)
		_ = m.CloseInvite(ctx, e.Invite)
		return nil
	}
	key, err := m.dataKey(nr)
	if err != nil {
		return err
	}
	box, err := network.WrapDataKey(nr, key, e.Device.BoxKey)
	if err != nil {
		return err
	}
	if err := putKeys(ctx, c, relay.WrappedKeys{Epoch: nr.Epoch, Devices: map[string][]byte{e.Device.ID: box}}); err != nil {
		return fmt.Errorf("the kakel is in the roster, but the hub didn't keep its key yet. "+
			"This kakel sends it again when it next reaches the hub: %w", err)
	}
	// The other relays: the roster first, so they let the new kakel in,
	// then its key.
	m.spread(ctx, c.Addr, false)
	_ = m.CloseInvite(ctx, e.Invite)
	return nil
}

// signApproval fetches the newest roster and signs the version after it
// with the kakel that sent e in. nr is nil when the newest roster has
// it in already.
func (m *Member) signApproval(ctx context.Context, c *relay.NetworkClient, e network.Enrolment,
	admin ed25519.PrivateKey, more func(next *network.Roster) error) (sr network.SignedRoster, r, nr *network.Roster, err error) {
	if _, err = m.pullWith(ctx, c); err != nil {
		return sr, nil, nil, err
	}
	if r, err = m.Roster(); err != nil {
		return sr, nil, nil, err
	}
	if !r.IsAdminKey(admin.Public().(ed25519.PublicKey)) {
		return sr, nil, nil, errors.New("the admin key in your secrets is not one the roster names")
	}
	if _, in := r.Device(e.Device.ID); in {
		// Its admin key came with it: one added after would belong to no
		// kakel (network.ErrLooseKey).
		return sr, r, nil, nil
	}
	next := r.Next()
	if _, had := next.Secrets.Reader(e.Device.ID); had {
		// Its line from before it left never counts again.
		next.DropSecretsReaders()
	}
	d := e.Device
	d.Admin = nil
	// A key the roster names already is another's: never tied to this
	// one, so removing it can't take that key off.
	if d.Role == network.RoleAdmin && len(e.Admin) == ed25519.PublicKeySize && !r.IsAdminKey(e.Admin) {
		next.Admins = append(next.Admins, slices.Clone(e.Admin))
		// Tied to it, so removing it takes the key off too.
		d.Admin = slices.Clone(e.Admin)
	}
	next.Devices = append(next.Devices, d)
	if more != nil {
		if err := more(&next); err != nil {
			return sr, nil, nil, err
		}
	}
	sr, nr, err = network.Sign(next, admin)
	return sr, r, nr, err
}

// putKeys keeps wrapped keys on the relay, trying three times.
func putKeys(ctx context.Context, c *relay.NetworkClient, k relay.WrappedKeys) error {
	var err error
	for try := range 3 {
		if try > 0 && !sleepCtx(ctx, time.Duration(try)*500*time.Millisecond) {
			return ctx.Err()
		}
		if err = c.PutKeys(ctx, k); err == nil {
			return nil
		}
	}
	return err
}

// sleepCtx waits d, or until ctx is done, and reports whether it waited.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// MendKeys wraps the data key for each kakel in the roster the relay
// holds none for, and for the recovery code when the relay holds none
// for it. A key push cut short after its roster went, by a lost
// connection or a relay that said no, is made good this way on the next
// refresh. Only an admin kakel in the network does it. It reports
// whether it sent any.
//
// First it finishes a key replacement or a removal that stopped half
// way (finishKeys, finishRotation). It does so on every relay in the
// roster, and returns nil when one answered.
func (m *Member) MendKeys(ctx context.Context) (bool, error) {
	if !m.Joined() {
		return false, nil
	}
	sent := false
	err := m.eachRelay(ctx, answerWithin, func(ctx context.Context, c *relay.NetworkClient) error {
		did, err := m.MendKeysOn(ctx, c)
		sent = sent || did
		return err
	})
	return sent, err
}

// MendKeysOn is MendKeys on the relay c reaches: each relay holds the
// keys of its own.
func (m *Member) MendKeysOn(ctx context.Context, c *relay.NetworkClient) (bool, error) {
	if !m.Joined() {
		return false, nil
	}
	m.finishKeys(ctx)
	return m.mendKeysOn(ctx, c)
}

// mendKeysOn is MendKeysOn but for finishKeys: for spread, which runs in
// the middle of a key replacement too.
func (m *Member) mendKeysOn(ctx context.Context, c *relay.NetworkClient) (bool, error) {
	m.finishRotation(ctx, c)
	if m.Info.Role != network.RoleAdmin || !m.Joined() {
		return false, nil
	}
	if _, err := m.pullWith(ctx, c); err != nil {
		return false, err
	}
	r, err := m.Roster()
	if err != nil {
		return false, err
	}
	if _, in := r.Device(m.Info.Device); !in {
		return false, nil
	}
	key, err := m.dataKey(r)
	if err != nil {
		return false, err
	}
	kp, err := c.Keys(ctx)
	if err != nil {
		return false, err
	}
	var held relay.WrappedKeys
	if i := slices.IndexFunc(kp.Keys, func(k relay.WrappedKeys) bool { return k.Epoch == r.Epoch }); i >= 0 {
		held = kp.Keys[i]
	}
	out := relay.WrappedKeys{Epoch: r.Epoch, Devices: map[string][]byte{}}
	for _, d := range r.Devices {
		if len(held.Devices[d.ID]) > 0 || !network.ReadsData(d) {
			continue
		}
		box, err := network.WrapDataKey(r, key, d.BoxKey)
		if err != nil {
			return false, err
		}
		out.Devices[d.ID] = box
	}
	if len(held.Recovery) == 0 {
		if out.Recovery, err = network.WrapDataKey(r, key, r.RecoveryBoxKey); err != nil {
			return false, err
		}
	}
	if len(out.Devices) == 0 && len(out.Recovery) == 0 {
		return false, nil
	}
	if err := c.PutKeys(ctx, out); err != nil {
		return false, err
	}
	return true, nil
}

// JoinRequest is what joining a network takes.
type JoinRequest struct {
	// Link is the invite, as a kakel://network link or its one line.
	Link string
	// DeviceName is what this kakel is called in the network.
	DeviceName string
	// Admin is the public half of this kakel's own admin key, which an
	// invite for a laptop or desktop needs, and AdminItem the vault item
	// holding it. A server holds none.
	Admin     ed25519.PublicKey
	AdminItem string
	// Vault is the public half of this kakel's vault key, for a laptop or
	// desktop, so that it can be let in to the synced secrets with the same
	// yes, and VaultItem the vault item holding it. Nil for none: it asks for
	// them later then (AskSecrets).
	Vault     *ecdh.PublicKey
	VaultItem string
}

// ReadInvite reads an invite link, and says what is wrong with it as a
// person reads it: one late, from a newer kakel, or not an invite.
func ReadInvite(link string, now time.Time) (relay.NetworkLink, network.Invite, error) {
	nl, err := parseLink(link)
	if err != nil {
		return nl, network.Invite{}, inviteWords(err)
	}
	inv, err := network.ParseInvite(nl.Invite)
	if err != nil {
		return nl, inv, inviteWords(err)
	}
	if inv.Expired(now) {
		return nl, inv, inviteWords(network.ErrInviteExpired)
	}
	if len(inv.Relays) == 0 {
		return nl, inv, errors.New("the invite names no hub")
	}
	return nl, inv, nil
}

// ErrServerInvite says a kakel that holds no admin key was handed an
// invite for a laptop or desktop.
var ErrServerInvite = errors.New("this invite is for a laptop or desktop. A server joins with an invite for a server: make one with Add a computer › Server")

// afterSent, when a test sets it, runs once a join is sent, and before that is noted.
var afterSent func(m *Member)

// sendWithin is how long a relay that answered may take to take a join, and to
// give it back: a network may go quiet in the middle. Tests shorten it.
var sendWithin = answerWithin

// Join starts joining the network an invite link is to: it checks the
// invite with the relay, makes this kakel's keys, keeps them, and sends
// them to the kakel that made the invite, through the relay, with the
// admin key's public half for a laptop or desktop. It then waits to be let
// in: see StandOfJoin. With NoAnswerError nothing the invite names answered, and
// nothing is kept. A late or used invite is refused with a
// sentence saying which.
func Join(ctx context.Context, root string, req JoinRequest, now time.Time) (*Member, error) {
	nl, inv, err := ReadInvite(req.Link, now)
	if err != nil {
		return nil, err
	}
	admin, item := req.Admin, req.AdminItem
	if inv.Role != network.RoleAdmin {
		admin, item = nil, ""
		req.Vault, req.VaultItem = nil, ""
	} else if len(admin) != ed25519.PublicKeySize {
		return nil, ErrServerInvite
	}
	deviceName := req.DeviceName
	if m, err := Find(root); err != nil || m != nil {
		if err == nil {
			err = ErrInNetwork
		}
		return nil, err
	}
	// The relays in the invite's order: the first that answers is the
	// one the enrolment goes to. One that doesn't know the invite may
	// have been away as it was made: the next is tried, and the refusal
	// said only when every relay refused.
	var ic *relay.NetworkClient
	var pull relay.RosterPull
	var errs []error
	var refusal error
	for _, rl := range inv.Relays {
		c := inviteClient(rl, inv)
		each, cancel := context.WithTimeout(ctx, answerWithin)
		p, err := c.Rosters(each, 0)
		cancel()
		if err == nil {
			ic, pull = c, p
			break
		}
		c.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if unknownKey(err) {
			if refusal == nil {
				refusal = err
			}
			continue
		}
		var ref *relay.NetRefusedError
		if errors.As(err, &ref) {
			return nil, joinWords(err, inv)
		}
		errs = append(errs, err)
	}
	if ic == nil {
		if refusal != nil && len(errs) == 0 {
			return nil, joinWords(refusal, inv)
		}
		return nil, &NoAnswerError{Invite: inv, Err: errors.Join(errs...)}
	}
	defer ic.Close()
	var trusted *network.Roster
	var first network.SignedRoster
	for _, sr := range pull.Rosters {
		if r, err := network.Trust(sr, inv.RosterHash); err == nil {
			trusted, first = r, sr
			break
		}
	}
	if trusted == nil {
		return nil, errors.New("the hub doesn't hold the roster the invite names: it may not be your hub")
	}
	keys, err := NewKeys()
	if err != nil {
		return nil, err
	}
	dev := keys.Line(inv.Role)
	var vault *network.VaultKey
	if req.Vault != nil {
		vk, err := network.SignVaultKey(inv.Network, req.Vault, admin, keys.Device)
		if err != nil {
			return nil, err
		}
		vault = &vk
	}
	sealed, err := inv.Enrol(deviceName, dev, keys.Device, admin, vault)
	if err != nil {
		return nil, err
	}
	words, err := inv.JoinWords(nl.Invite, sealed)
	if err != nil {
		return nil, err
	}
	m, err := start(root, Info{Network: inv.Network, Name: nl.Name, Device: dev.ID, DeviceName: deviceName, Role: inv.Role,
		AdminItem: item, VaultItem: req.VaultItem, Joining: &Joining{Invite: nl.Invite, Expires: inv.Expires}}, keys)
	if err != nil {
		return nil, err
	}
	m.Info.Joining.Words, m.Info.Joining.Sealed = words, sealed
	if err := m.Store.StartRoster(first, trusted); err != nil {
		m.abandon()
		return nil, err
	}
	for _, l := range inv.HubLAN {
		m.SetHubLAN(l.Relay, l.Addrs)
	}
	// In its place before it is sent: a kakel that ends now still has the
	// keys that the other one is asked to let in.
	if err := m.settle(); err != nil {
		m.abandon()
		return nil, err
	}
	each, over := context.WithTimeout(ctx, sendWithin)
	err = ic.SendEnrolment(each, inv.ID(), sealed)
	over()
	if err == nil {
		if afterSent != nil {
			afterSent(m)
		}
		m.sent()
	} else {
		// It may have come through with the answer lost.
		back, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendWithin)
		defer cancel()
		if relay.AnsweredStatus(err) != http.StatusConflict {
			_ = withdraw(back, inv)
		}
		_ = m.Leave()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if relay.AnsweredStatus(err) == 0 && !unknownKey(err) {
			return nil, &NoAnswerError{Invite: inv, Err: err}
		}
		return nil, joinWords(err, inv)
	}
	return m, nil
}

// notHere reports whether err is a relay saying it doesn't know this
// key or this invite (403 or 404): another relay may, as one that was
// away when it was made doesn't.
func notHere(err error) bool {
	var ref *relay.NetRefusedError
	return errors.As(err, &ref) && (ref.Status == http.StatusForbidden || ref.Status == http.StatusNotFound)
}

// parseLink reads an invite as kakel://network?… or as its one line.
func parseLink(s string) (relay.NetworkLink, error) {
	if relay.IsNetworkLink(s) {
		l, err := relay.ParseNetworkLink(s)
		if errors.Is(err, relay.ErrNewerLink) {
			return l, err
		}
		if err != nil {
			return l, errors.New("that is not an invite: copy the whole line, which starts with kakel://network")
		}
		return l, nil
	}
	return relay.NetworkLink{Invite: s}, nil
}

// inviteWords says what is wrong with an invite as a person reads it.
func inviteWords(err error) error {
	switch {
	case errors.Is(err, network.ErrInviteExpired):
		return errors.New("this invite ran out: an invite is good for 15 minutes. Make a new one on a computer that is in the network")
	case errors.Is(err, network.ErrInviteUsed):
		return errors.New("this invite was used already: each invite lets one computer in. If that wasn't you, choose None of these where it asks. Then make a new one")
	case errors.Is(err, network.ErrNewerInvite), errors.Is(err, relay.ErrNewerLink):
		return errors.New("this invite needs a newer kakel: update kakel, then use the invite again")
	case errors.Is(err, network.ErrNotInvite):
		return errors.New("that is not an invite: copy the whole line, which starts with kakel://network")
	}
	return err
}

// errInviteWithdrawn says a join with the invite was cancelled before
// anybody let it in, as with Ctrl+C or Cancel: nobody came in by it.
var errInviteWithdrawn = errors.New("a join with this invite was cancelled before anybody let it in, and an invite works once. " +
	"Make a new one on a laptop or desktop in the network: Add a computer…")

// errInviteClosed says the kakel that made the invite closed it.
var errInviteClosed = errors.New("this invite was closed where it was made. Make a new one there")

// joinWords says why the relay turned a join away.
func joinWords(err error, inv network.Invite) error {
	var ref *relay.NetRefusedError
	switch {
	case relay.AnsweredStatus(err) == http.StatusConflict:
		return inviteWords(network.ErrInviteUsed)
	case errors.As(err, &ref) && ref.Status == http.StatusGone && ref.Why == relay.InviteWithdrawn:
		return errInviteWithdrawn
	case errors.As(err, &ref) && ref.Status == http.StatusGone && ref.Why == relay.InviteUsed:
		return inviteWords(network.ErrInviteUsed)
	case errors.As(err, &ref) && ref.Status == http.StatusGone && ref.Why == relay.InviteClosed:
		return errInviteClosed
	case relay.AnsweredStatus(err) == http.StatusNotFound:
		return ErrInviteGone
	case inv.Expired(time.Now()):
		return inviteWords(network.ErrInviteExpired)
	}
	return fmt.Errorf("%w (%v)", ErrInviteGone, err)
}

// Joined reports whether this kakel is in the roster, and so in the
// network.
func (m *Member) Joined() bool { return m.Joining() == nil }

// Joining is the join this kakel waits for, nil once it is in.
func (m *Member) Joining() *Joining {
	m.infoMu.RLock()
	defer m.infoMu.RUnlock()
	return m.Info.Joining
}

// Change changes Info. Nothing else writes it once the member is open.
func (m *Member) Change(f func(*Info)) {
	m.infoMu.Lock()
	defer m.infoMu.Unlock()
	f(&m.Info)
}

// Told is Info as it is now, while a step beside may change it.
func (m *Member) Told() Info {
	m.infoMu.RLock()
	defer m.infoMu.RUnlock()
	return m.Info
}

// Approved checks once whether the kakel that made the invite approved
// this one: the relay lets this kakel's device key in only once the
// roster lists it. Approved, it takes the roster and its data key,
// keeps them, and says its name to the other kakels. It reports true
// once joined. A relay that does not answer yet is no error: it is
// false, and the caller asks again.
func (m *Member) Approved(ctx context.Context) (bool, error) {
	in, _, err := m.approved(ctx)
	return in, err
}

// approved is Approved, and reports too whether a hub refused this kakel's key.
func (m *Member) approved(ctx context.Context) (in, refused bool, err error) {
	if m.Joined() {
		return true, false, nil
	}
	// Any relay in the roster's order that lets this kakel in: the one
	// the approval went to first may be away.
	c, err := m.answering(ctx)
	if err != nil {
		refused = unknownKey(err)
		var ref *relay.NetRefusedError
		if errors.As(err, &ref) {
			return false, refused, err
		}
		// Not let in yet: not approved, or the relays are away.
		return false, refused, nil
	}
	defer c.Close()
	r, err := m.Roster()
	if err != nil {
		return false, false, err
	}
	if _, ok := r.Device(m.Info.Device); !ok {
		return false, false, nil
	}
	kp, err := c.Keys(ctx)
	if err != nil {
		return false, false, nil
	}
	i := slices.IndexFunc(kp.Keys, func(k relay.WrappedKeys) bool { return k.Epoch == r.Epoch })
	if i < 0 || len(kp.Keys[i].Devices[m.Info.Device]) == 0 {
		// In the roster; its key follows a moment after.
		return false, false, nil
	}
	if err := m.ours(func() error {
		if err := m.Store.PutWrappedKey(r, kp.Keys[i].Devices[m.Info.Device], m.keys().Box); err != nil {
			return fmt.Errorf("the data key on the hub doesn't open: %w", err)
		}
		if r := m.joinedWith(); r != nil {
			if err := m.agree(r); err != nil {
				return err
			}
		}
		m.Change(func(i *Info) { i.Joining = nil })
		return m.saveLocked()
	}); err != nil {
		return false, false, err
	}
	_ = m.PushName(ctx)
	return true, false, nil
}

// GaveUp reports whether a join has waited so long nobody will approve
// it: a little past the invite's end. A kakel the roster lists already
// never gives up: it is in, and only waits for its key, which an admin
// kakel sends on its next refresh.
func (m *Member) GaveUp(now time.Time) bool {
	j := m.Joining()
	if j == nil {
		return false
	}
	after := waitsAfter
	if j.Words == "" {
		after = oldWaitsAfter
	}
	if !now.After(time.Unix(j.Expires, 0).Add(after)) {
		return false
	}
	_, in := m.Device()
	return !in
}

// codeRefused is the error for a relay the roster lists that turns the
// recovery code away, err being how. It holds a version with a newer
// code, or it no longer knows the network: it lost its data with no
// claim open, or another network took it.
func codeRefused(rl network.Relay, err error) error {
	log.Printf("network: recover: the hub at %s refused the recovery code: %v", rl.Where(), err)
	return fmt.Errorf("the hub at %s doesn't let this recovery code in, so nothing was changed. "+
		"A newer code may have replaced this one: if so, use the newest code. "+
		"Or that hub no longer knows this network, because it lost its data or another network took it over: "+
		"if it lost its data, run kakel -relay -network-claim -dir <its folder> on it, then recover again", rl.Where())
}

// typedClient reaches the relay typed for a recovery, signed in with key:
// over TCP at its address, and with the door key over UDP there too,
// beside TCP, as a hub on UDP alone answers only that way.
func typedClient(typed network.Relay, door []byte, key ed25519.PrivateKey) *relay.NetworkClient {
	c := clientFor(typed, key)
	if len(door) == network.DoorKeySize {
		c.Hub = &relay.HubWay{Addr: typed.Address, Door: slices.Clone(door), Pool: hubPool, TCP: true}
	}
	return c
}

// recoverWays reaches the relays of a recovery: each at its own ways, as
// the roster has them, with the network's door key; the relay typed at
// the address typed too.
type recoverWays struct {
	typed network.Relay
	door  []byte
}

// inRoster is the relay typed as r lists it, found by its pin; the relay
// typed itself when r doesn't list it, or lists it with no hub: it was
// reached at the address typed.
func (w *recoverWays) inRoster(r *network.Roster) network.Relay {
	i := slices.IndexFunc(r.Relays, func(rl network.Relay) bool { return bytes.Equal(rl.Pin, w.typed.Pin) })
	if i < 0 || r.Relays[i].Hub == nil {
		return w.typed
	}
	return r.Relays[i]
}

// client reaches rl signed in with key.
func (w *recoverWays) client(rl network.Relay, key ed25519.PrivateKey) *relay.NetworkClient {
	if !bytes.Equal(rl.Pin, w.typed.Pin) {
		return hubClient(rl, key, w.door, nil, false, nil)
	}
	if rl.Hub == nil {
		return typedClient(w.typed, w.door, key)
	}
	return hubClient(rl, key, w.door, []string{w.typed.Address}, false, nil)
}

// readToRecover is recoverOn. Tests swap it to make a relay slow, or
// change it, just when the recovery first reads it.
var readToRecover = recoverOn

// emptyWithin is how long a recovery waits for a relay that holds no
// roster to be given one. A relay that lost its roster is given it back
// by the first kakel of the network that dials it, and a kakel that
// dialled in vain for a while waits longer between tries: a relay just
// started again is often still empty when the code is typed.
var emptyWithin = 45 * time.Second

// emptyAgain is how often it asks an empty relay again.
var emptyAgain = 2 * time.Second

// emptyWait is the roster the relay rc reaches holds, waiting up to
// emptyWithin for one while it holds none. door says a door key was
// given, so UDP was tried too.
func emptyWait(ctx context.Context, rc *relay.NetworkClient, rl network.Relay, door bool) (relay.RosterPull, error) {
	end := time.Now().Add(emptyWithin)
	said := false
	for {
		pull, err := rc.Rosters(ctx, 0)
		if err != nil {
			if !door && !relay.KeyRefused(err) {
				return pull, fmt.Errorf("the hub at %s didn't answer over TCP. Check the address and the fingerprint. "+
					"If it takes your computers over UDP alone, give its UDP port and its door key, kept in the file door_key in the hub's -dir: %w",
					rl.Where(), err)
			}
			if !relay.KeyRefused(err) {
				return pull, fmt.Errorf("the hub at %s didn't answer over UDP or TCP. Check the address, the fingerprint and the door key: %w",
					rl.Where(), err)
			}
			return pull, fmt.Errorf("the hub at %s didn't let the recovery code in. Check the address, the fingerprint and the code: %w",
				rl.Where(), err)
		}
		if len(pull.Rosters) > 0 {
			return pull, nil
		}
		if !said {
			log.Printf("network: the hub at %s holds no roster yet: waiting up to %s for a kakel of yours to give it its copy", rl.Where(), emptyWithin)
			said = true
		}
		if !time.Now().Before(end) {
			return pull, ErrEmptyRelay
		}
		if !sleepCtx(ctx, emptyAgain) {
			return pull, ctx.Err()
		}
	}
}

// recoverChain is the newest roster version in pull the recovery code
// vouched for, checked along the chain from the version it vouched for.
func recoverChain(pull relay.RosterPull, code network.RecoveryCode) (*network.Roster, error) {
	if len(pull.Rosters) == 0 || pull.Vouch == nil {
		return nil, ErrNoVouch
	}
	var r *network.Roster
	err := ErrNoVouch
	for i := range pull.Rosters {
		if r, err = network.Recover(pull.Rosters[i:], pull.Vouch.Sig, code); !errors.Is(err, network.ErrUntrusted) {
			break
		}
	}
	switch {
	case errors.Is(err, network.ErrUntrusted):
		return nil, ErrNoVouch
	case errors.Is(err, network.ErrCodeReplaced):
		return nil, ErrSheetReplaced
	}
	return r, err
}

// recoverOn is recoverChain with the roster the relay rl holds, given a
// while to answer, and the pull it came from.
func recoverOn(ctx context.Context, ways *recoverWays, rl network.Relay, code network.RecoveryCode) (*network.Roster, relay.RosterPull, error) {
	ctx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	c := ways.client(rl, code.AdminKey())
	defer c.Close()
	pull, err := c.Rosters(ctx, 0)
	if err != nil {
		return nil, pull, err
	}
	r, err := recoverChain(pull, code)
	return r, pull, err
}

// holds is holdsKnown, for one that has to know that it does.
func holds(ctx context.Context, c *relay.NetworkClient, sr network.SignedRoster) bool {
	took, _ := holdsKnown(ctx, c, sr)
	return took
}

// pushFirst sends Create's first roster. Tests swap it to lose the
// relay's answer.
var pushFirst = (*relay.NetworkClient).PushRosters

// holdsWithin is how long Create asks again whether the relay took its
// first roster, after the push itself failed.
var holdsWithin = 10 * time.Second

// holdsKnown reports whether the relay's newest roster is sr, and whether it
// answered at all: a relay that can't be asked neither holds nor lacks the roster, as far as
// anyone knows.
func holdsKnown(ctx context.Context, c *relay.NetworkClient, sr network.SignedRoster) (took, known bool) {
	p, err := c.Rosters(ctx, 0)
	if err != nil {
		return false, false
	}
	return len(p.Rosters) > 0 && bytes.Equal(p.Rosters[len(p.Rosters)-1].Data, sr.Data), true
}
