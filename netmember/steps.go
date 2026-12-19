package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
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
// The code is shown once, and is never written anywhere by kakel.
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
			return nil, none, errors.New("a hub needs its door key: paste the relay's claim line whole")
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
				return nil, code, fmt.Errorf("couldn't tell whether the relay took the network (%w), and this kakel couldn't keep its copy (%v). "+
					"Keep the recovery code: recover the network with it", err, serr)
			}
			return m, code, fmt.Errorf("couldn't tell whether the relay at %s took the network: %w. "+
				"This kakel kept it; keep the recovery code too", req.Relay.Where(), err)
		}
	}
	// The relay is this network's now. A failed key push is sent again
	// by MendKeys on the next refresh.
	_ = putKeys(ctx, c, relay.KeysOf(ro.Epoch, wrapped))
	if err := m.settle(); err != nil {
		return nil, code, fmt.Errorf("the relay holds the network, but this kakel couldn't keep its copy (%w). "+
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
		what := "relay"
		if rl.Hub != nil {
			what = "hub"
		}
		return fmt.Errorf("the %s at %s said no: %s", what, rl.Where(), ref.Why)
	}
	if rl.Hub != nil {
		return fmt.Errorf("couldn't reach the hub at %s with the fingerprint %s. Check its address, and the fingerprint it printed: %w",
			rl.Where(), relay.Fingerprint(rl.Pin), err)
	}
	return fmt.Errorf("couldn't reach a relay at %s with the fingerprint %s. Check the address, and the fingerprint the relay printed: %w",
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

// CloseInvite closes an invite on the relay: its key is let in no more.
func (m *Member) CloseInvite(ctx context.Context, id string) error {
	return m.eachRelay(ctx, answerWithin, func(ctx context.Context, c *relay.NetworkClient) error {
		return c.CloseInvite(ctx, id)
	})
}

// Enrolment fetches the enrolment sent for the invite id and opens it,
// which uses the invite up. It is false while none has been sent.
func (m *Member) Enrolment(ctx context.Context, id string, now time.Time) (network.Enrolment, bool, error) {
	// The kakel joining sent it to the first relay that answered it:
	// any of them.
	var sealed []byte
	err := m.eachRelay(ctx, answerWithin, func(ctx context.Context, c *relay.NetworkClient) error {
		if len(sealed) > 0 {
			return nil
		}
		got, err := c.Enrolment(ctx, id)
		if len(got) > 0 {
			sealed = got
		}
		return err
	})
	if len(sealed) == 0 {
		return network.Enrolment{}, false, err
	}
	e, err := m.Store.Enrol(id, sealed, now)
	if err != nil {
		return network.Enrolment{}, false, err
	}
	return e, true, nil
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
// only ever called after the user compared fingerprints.
//
// When another admin pushed a version first, it fetches that one and
// signs again on top of it, a few times. When the relay doesn't take
// the key, the kakel is in the roster all the same: the key goes on the
// next refresh (MendKeys).
func (m *Member) Approve(ctx context.Context, e network.Enrolment, admin ed25519.PrivateKey) error {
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
		sr, r, nr, err = m.signApproval(ctx, c, e, admin)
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
		return fmt.Errorf("the kakel is in the roster, but the relay didn't keep its key yet. "+
			"This kakel sends it again when it next reaches the relay: %w", err)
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
	admin ed25519.PrivateKey) (sr network.SignedRoster, r, nr *network.Roster, err error) {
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
}

// ReadInvite reads an invite link, and says what is wrong with it as a
// person reads it: one late, from a newer kakel, or not an invite.
func ReadInvite(link string, now time.Time) (relay.NetworkLink, network.Invite, error) {
	nl, err := parseLink(strings.TrimSpace(link))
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
		return nl, inv, errors.New("the invite names no relay")
	}
	return nl, inv, nil
}

// ErrServerInvite says a kakel that holds no admin key was handed an
// invite for a laptop or desktop.
var ErrServerInvite = errors.New("this invite is for a laptop or desktop. A server joins with an invite for a server: make one with Add a kakel › Server")

// Join starts joining the network an invite link is to: it checks the
// invite with the relay, makes this kakel's keys, keeps them, and sends
// them to the kakel that made the invite, through the relay, with the
// admin key's public half for a laptop or desktop. It then waits for
// approval: see Approved. A late or used invite is refused with a
// sentence saying which.
func Join(ctx context.Context, root string, req JoinRequest, now time.Time) (*Member, error) {
	nl, inv, err := ReadInvite(req.Link, now)
	if err != nil {
		return nil, err
	}
	admin, item := req.Admin, req.AdminItem
	if inv.Role != network.RoleAdmin {
		admin, item = nil, ""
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
		c := hubClient(rl, inv.EnrolKey(), inv.DoorKey, inv.LANOf(rl.Address), false, nil)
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
		if notHere(err) {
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
		return nil, joinWords(errors.Join(errs...), inv)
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
		return nil, errors.New("the relay doesn't hold the roster the invite names: it may not be your relay")
	}
	keys, err := NewKeys()
	if err != nil {
		return nil, err
	}
	dev := keys.Line(inv.Role)
	sealed, err := inv.Enrol(deviceName, dev, keys.Device, admin)
	if err != nil {
		return nil, err
	}
	m, err := start(root, Info{Network: inv.Network, Name: nl.Name, Device: dev.ID, DeviceName: deviceName, Role: inv.Role,
		AdminItem: item, Joining: &Joining{Invite: inv.String(), Expires: inv.Expires}}, keys)
	if err != nil {
		return nil, err
	}
	if err := m.Store.StartRoster(first, trusted); err != nil {
		m.abandon()
		return nil, err
	}
	for _, l := range inv.HubLAN {
		m.SetHubLAN(l.Relay, l.Addrs)
	}
	if err := ic.SendEnrolment(ctx, inv.ID(), sealed); err != nil {
		m.abandon()
		return nil, joinWords(err, inv)
	}
	if err := m.settle(); err != nil {
		m.abandon()
		return nil, err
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
			return l, errors.New("that is not an invite: paste the whole kakel://network link")
		}
		return l, nil
	}
	return relay.NetworkLink{Invite: s}, nil
}

// inviteWords says what is wrong with an invite as a person reads it.
func inviteWords(err error) error {
	switch {
	case errors.Is(err, network.ErrInviteExpired):
		return errors.New("this invite ran out: an invite is good for 15 minutes. Ask for a new one")
	case errors.Is(err, network.ErrInviteUsed):
		return errors.New("this invite was used already: each invite lets one kakel in. Ask for a new one")
	case errors.Is(err, network.ErrNewerInvite), errors.Is(err, relay.ErrNewerLink):
		return errors.New("this invite needs a newer kakel: update kakel, then use the invite again")
	case errors.Is(err, network.ErrNotInvite):
		return errors.New("that is not an invite: paste the whole kakel://network link")
	}
	return err
}

// errInviteClosed says the kakel that made the invite closed it.
var errInviteClosed = errors.New("this invite was closed by the kakel that made it. Ask for a new one")

// joinWords says why the relay turned a join away.
func joinWords(err error, inv network.Invite) error {
	var ref *relay.NetRefusedError
	switch {
	case errors.As(err, &ref) && ref.Status == http.StatusConflict:
		return inviteWords(network.ErrInviteUsed)
	case errors.As(err, &ref) && ref.Status == http.StatusGone && ref.Why == relay.InviteUsed:
		return inviteWords(network.ErrInviteUsed)
	case errors.As(err, &ref) && ref.Status == http.StatusGone && ref.Why == relay.InviteClosed:
		return errInviteClosed
	case errors.As(err, &ref) && ref.Status == http.StatusNotFound:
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
	if m.Joined() {
		return true, nil
	}
	// Any relay in the roster's order that lets this kakel in: the one
	// the approval went to first may be away.
	c, err := m.answering(ctx)
	if err != nil {
		var ref *relay.NetRefusedError
		if errors.As(err, &ref) {
			return false, err
		}
		// Not let in yet: not approved, or the relays are away.
		return false, nil
	}
	defer c.Close()
	r, err := m.Roster()
	if err != nil {
		return false, err
	}
	if _, ok := r.Device(m.Info.Device); !ok {
		return false, nil
	}
	kp, err := c.Keys(ctx)
	if err != nil {
		return false, nil
	}
	i := slices.IndexFunc(kp.Keys, func(k relay.WrappedKeys) bool { return k.Epoch == r.Epoch })
	if i < 0 || len(kp.Keys[i].Devices[m.Info.Device]) == 0 {
		// In the roster; its key follows a moment after.
		return false, nil
	}
	if err := m.Store.PutWrappedKey(r, kp.Keys[i].Devices[m.Info.Device], m.Keys.Box); err != nil {
		return false, fmt.Errorf("the data key on the relay doesn't open: %w", err)
	}
	m.Change(func(i *Info) { i.Joining = nil })
	if err := m.Save(); err != nil {
		return false, err
	}
	_ = m.PushName(ctx)
	return true, nil
}

// GaveUp reports whether a join has waited so long nobody will approve
// it: an hour past the invite's end. A kakel the roster lists already
// never gives up: it is in, and only waits for its key, which an admin
// kakel sends on its next refresh.
func (m *Member) GaveUp(now time.Time) bool {
	j := m.Joining()
	if j == nil || !now.After(time.Unix(j.Expires, 0).Add(time.Hour)) {
		return false
	}
	_, in := m.Device()
	return !in
}

// RecoverRequest is what recovering a network takes.
type RecoverRequest struct {
	// Relay is the relay typed: its address and its pin.
	Relay network.Relay
	// Door is the network's door key, when it was given: kakel -relay
	// prints it at each start. With it the relay typed is tried over
	// UDP beside TCP, as a hub on UDP alone needs. Without it, TCP only,
	// until the roster read gives the door key for the others.
	Door       []byte
	Code       network.RecoveryCode
	DeviceName string
	// Admin is the admin key this kakel will hold, kept in the vault.
	Admin ed25519.PrivateKey
}

// Recover takes the network back on a fresh kakel with the recovery
// code: the relay hands over the roster the code vouched for and the
// versions after, and the data key wrapped for the code. This kakel
// joins as an admin, signed in by the recovery key, with a new recovery
// code in place of the old one, which it returns to show once.
//
// The relay typed is asked first; the other relays its roster lists are
// asked too, for a newer chain or for the data key of the newest epoch,
// which a relay away when the key was replaced lacks. The new version
// goes to every relay that answers, while the old code still opens it.
//
// Every relay the roster lists is read again before any is given the
// new version: one that holds newer versions, or turns the code away,
// stops the recovery with nothing pushed. One that can't be read is
// given nothing and named in Recovered.Unreached.
//
// The data key stays the one it was, so the config opens as it is; the
// old code can still read it until the key is next replaced (#355).
func Recover(ctx context.Context, root string, req RecoverRequest) (*Member, Recovered, error) {
	var none Recovered
	rc := typedClient(req.Relay, req.Door, req.Code.AdminKey())
	defer rc.Close()
	pull, err := emptyWait(ctx, rc, req.Relay, len(req.Door) > 0)
	if err != nil {
		return nil, none, err
	}
	if pull.Vouch == nil {
		return nil, none, ErrNoVouch
	}
	r, err := recoverChain(pull, req.Code)
	if err != nil {
		return nil, none, err
	}
	ways := &recoverWays{typed: req.Relay, door: r.DoorKey}
	if len(ways.door) == 0 {
		ways.door = req.Door
	}
	// The relay typed, as the roster has it: a hub is reached at its own
	// ways from here on, and at the address typed beside them.
	src, chain := ways.inRoster(r), pull.Rosters
	// The other relays the roster lists may hold versions the relay
	// typed lacks, as one that was away when the last change was made:
	// the newest chain the code opens is taken, from the relay that
	// holds it, and the relays that chain lists are asked too. A relay
	// is known by its pin: a hub's Address is a made-up name.
	asked := map[string]bool{string(req.Relay.Pin): true}
	queue := slices.Clone(r.Relays)
	for len(queue) > 0 {
		rl := queue[0]
		queue = queue[1:]
		if asked[string(rl.Pin)] {
			continue
		}
		asked[string(rl.Pin)] = true
		theirs, tp, err := readToRecover(ctx, ways, rl, req.Code)
		switch {
		case errors.Is(err, errCodeReplaced):
			log.Printf("network: recover: the relay at %s holds a version that replaced the recovery code", rl.Where())
			return nil, none, err
		case relay.KeyRefused(err):
			// A relay the roster lists lets the code in no more once
			// it holds a version with a newer code: recovering on what
			// the other relays hold would fork the network back.
			return nil, none, codeRefused(rl, err)
		case err != nil:
			log.Printf("network: recover: couldn't read the roster on the relay at %s: %v", rl.Where(), err)
			continue
		case theirs.Network != r.Network:
			log.Printf("network: recover: the relay at %s holds another network's roster", rl.Where())
			continue
		}
		if theirs.Version > r.Version {
			r, src, chain = theirs, rl, tp.Rosters
			queue = append(queue, theirs.Relays...)
			if len(r.DoorKey) > 0 {
				ways.door = r.DoorKey
			}
		}
	}
	dk, err := recoveryKey(ctx, ways, r, src, req.Code)
	if err != nil {
		return nil, none, err
	}
	keys, err := NewKeys()
	if err != nil {
		return nil, none, err
	}
	code, err := network.NewRecoveryCode()
	if err != nil {
		return nil, none, err
	}
	dev := keys.Line(network.RoleAdmin)
	dev.Admin = req.Admin.Public().(ed25519.PublicKey)
	next := r.Next()
	next.Devices = append(next.Devices, dev)
	unknown := next.DropUnknown()
	if len(next.KeylessAdmins()) == 0 {
		// They belong to no kakel, so nobody would miss them but a thief.
		for _, k := range next.LooseKeys() {
			log.Printf("network: recover: took an admin key off that belongs to none of the computers")
			next.Admins = slices.DeleteFunc(next.Admins, func(a ed25519.PublicKey) bool { return bytes.Equal(a, k) })
		}
	}
	next.Admins = append(next.Admins, req.Admin.Public().(ed25519.PublicKey))
	next.RecoveryKey = code.AdminKey().Public().(ed25519.PublicKey)
	next.RecoveryBoxKey = code.BoxKey().PublicKey().Bytes()
	sr, nr, err := network.Sign(next, req.Code.AdminKey())
	if err != nil {
		return nil, none, err
	}
	vouch, err := code.Vouch(nr)
	if err != nil {
		return nil, none, err
	}
	wrapped, err := network.WrapForAll(nr, dk)
	if err != nil {
		return nil, none, err
	}
	vouched := &network.RecoveryVouch{Version: nr.Version, Sig: vouch}
	wk := relay.KeysOf(nr.Epoch, wrapped)
	// Every relay the roster lists is read before any is given sr: a
	// push to one while another holds versions this recovery didn't
	// see would be a fork the kakels settle for sr, signed by the
	// recovery key, which drops those versions everywhere.
	targets, unreached, err := readTargets(ctx, ways, src, nr.Relays, req.Code, chain, r, sr, vouched)
	defer func() {
		for _, t := range targets {
			t.rc.Close()
		}
	}()
	if err != nil {
		return nil, none, err
	}
	m, err := start(root, Info{Network: nr.Network, Device: dev.ID, DeviceName: req.DeviceName, Role: network.RoleAdmin}, keys)
	if err != nil {
		return nil, none, err
	}
	fail := func(err error) (*Member, Recovered, error) {
		m.abandon()
		return nil, none, err
	}
	if err := m.Store.StartRoster(sr, nr); err != nil {
		return fail(err)
	}
	if err := m.Store.PutVouch(nr.Version, vouch); err != nil {
		return fail(err)
	}
	if err := m.Store.PutWrappedKey(nr, wrapped.Devices[dev.ID], keys.Box); err != nil {
		return fail(err)
	}
	// The relay the chain came from first: the recovery stands on it.
	// Each other relay read is given the new version and its keys too,
	// while the old code still lets this kakel in there: once it holds
	// the new version, nothing else could. One behind is given the
	// versions it lacks first. One away is caught up by the syncs after,
	// as far as they can (#384).
	for i, t := range targets {
		each, cancel := ctx, context.CancelFunc(func() {})
		if i > 0 {
			each, cancel = context.WithTimeout(ctx, answerWithin)
		}
		err := t.give(each, ways, keys, sr, wk)
		cancel()
		switch {
		case err != nil && i == 0:
			return fail(err)
		case err != nil:
			log.Printf("network: recovered, but the relay at %s didn't take the new roster: %v", t.rl.Where(), err)
		}
	}
	if err := m.settle(); err != nil {
		return fail(err)
	}
	// The records come from every relay that answers: the first in the
	// roster may be away, and one given its roster back may not hold
	// the records yet.
	if err := m.SyncAll(ctx); err != nil {
		log.Printf("network: recovered, but no relay synced: %v", err)
	}
	// The name comes back from the other kakels' device records, when
	// the relay has them yet: this kakel knew nothing of the network but
	// the code. The roster is the relay's by now, so nothing here undoes
	// the recovery.
	_, _ = m.LearnName()
	_ = m.PushName(ctx)
	return m, Recovered{Code: code, Unreached: unreached, Unknown: unknown}, nil
}

// Recovered is what a recovery gives back besides the kakel.
type Recovered struct {
	// Code is the new recovery code, to show once.
	Code network.RecoveryCode
	// Unreached say where the relays the roster lists are that couldn't
	// be read just before the push, as network.Relay.Where does. They were given nothing,
	// and changes to the network made only there may be undone when the
	// kakels that sync with them settle the fork.
	Unreached []string
	// Unknown are the names of the fields left out, as this kakel doesn't
	// know them (SheetLook.Unknown).
	Unknown []string
}

// codeRefused is the error for a relay the roster lists that turns the
// recovery code away, err being how. It holds a version with a newer
// code, or it no longer knows the network: it lost its data with no
// claim open, or another network took it.
func codeRefused(rl network.Relay, err error) error {
	log.Printf("network: recover: the relay at %s refused the recovery code: %v", rl.Where(), err)
	return fmt.Errorf("the relay at %s doesn't let this recovery code in, so nothing was changed. "+
		"A newer code may have replaced this one: if so, use the newest code. "+
		"Or that relay no longer knows this network, because it lost its data or another network took it over: "+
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

// recoverTarget is a relay read just before the recovery pushes, and
// what takes it to the new version.
type recoverTarget struct {
	rl network.Relay
	// rc signs in with the old code.
	rc   *relay.NetworkClient
	push relay.RosterPush
}

// readTargets reads src, then each other relay in rls, with the old
// code, for the push that takes it from what it holds to sr (catchUp).
// One that holds versions after r, or another version at a height,
// stops it with nothing pushed anywhere, as one that turns the code
// away does. One that can't be read is left out and its address
// returned in unreached; src must be read. The targets come src first.
func readTargets(ctx context.Context, ways *recoverWays, src network.Relay, rls []network.Relay, old network.RecoveryCode, chain []network.SignedRoster,
	r *network.Roster, sr network.SignedRoster, vouch *network.RecoveryVouch) (targets []recoverTarget, unreached []string, err error) {
	all := []network.Relay{src}
	for _, rl := range rls {
		if !bytes.Equal(rl.Pin, src.Pin) {
			all = append(all, rl)
		}
	}
	for i, rl := range all {
		rc := ways.client(rl, old.AdminKey())
		each, cancel := ctx, context.CancelFunc(func() {})
		if i > 0 {
			each, cancel = context.WithTimeout(ctx, answerWithin)
		}
		push, err := catchUp(each, rc, rl, chain, r, sr, vouch)
		cancel()
		if err == nil {
			targets = append(targets, recoverTarget{rl: rl, rc: rc, push: push})
			continue
		}
		rc.Close()
		switch {
		case errors.Is(err, errRelayNewer):
			log.Printf("network: recover: the relay at %s holds versions this recovery didn't see: %v", rl.Where(), err)
			return targets, nil, fmt.Errorf("the relay at %s holds newer changes to the network than this recovery read, so nothing was changed: try again", rl.Where())
		case relay.KeyRefused(err):
			return targets, nil, codeRefused(rl, err)
		case i == 0:
			return targets, nil, err
		case errors.Is(err, ErrEmptyRelay):
			log.Printf("network: recover: the relay at %s holds no roster, so it is given none now: the kakels that sync with it give it its copy back", rl.Where())
		case errors.Is(err, errFarBehind):
			log.Printf("network: recover: the relay at %s is given nothing now, the syncs after catch it up: %v", rl.Where(), err)
		default:
			log.Printf("network: recover: couldn't read the relay at %s, so it is given nothing: %v", rl.Where(), err)
			unreached = append(unreached, rl.Where())
		}
	}
	return targets, unreached, nil
}

// give pushes t's versions to its relay, then the keys wrapped for sr,
// signed in as this kakel, whose device key keys holds.
func (t recoverTarget) give(ctx context.Context, ways *recoverWays, keys Keys, sr network.SignedRoster, wk relay.WrappedKeys) error {
	dc := ways.client(t.rl, keys.Device)
	defer dc.Close()
	// The old code is let in no more once the relay holds sr, which may
	// cut the request that pushed it before it answers.
	if _, err := t.rc.PushRosters(ctx, t.push); err != nil && !holds(ctx, dc, sr) {
		return relayWords(err, t.rl)
	}
	return putRecoveredKeys(ctx, dc, t.rl, wk)
}

// emptyWithin is how long Recover waits for a relay that holds no
// roster to be given one. A relay that lost its roster is given it back
// by the first kakel of the network that dials it, and a kakel that
// dialled in vain for a while waits longer between tries: a relay just
// started again is often still empty when the code is typed.
var emptyWithin = 45 * time.Second

// emptyAgain is how often Recover asks an empty relay again.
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
				return pull, fmt.Errorf("the relay at %s didn't answer over TCP. Check the address and the fingerprint. "+
					"If it takes your kakels over UDP alone, give its UDP port and its door key, kept in the file door_key in the relay's -dir: %w",
					rl.Where(), err)
			}
			if !relay.KeyRefused(err) {
				return pull, fmt.Errorf("the relay at %s didn't answer over UDP or TCP. Check the address, the fingerprint and the door key: %w",
					rl.Where(), err)
			}
			return pull, fmt.Errorf("the relay at %s didn't let the recovery code in. Check the address, the fingerprint and the code: %w",
				rl.Where(), err)
		}
		if len(pull.Rosters) > 0 {
			return pull, nil
		}
		if !said {
			log.Printf("network: the relay at %s holds no roster yet: waiting up to %s for a kakel of yours to give it its copy", rl.Where(), emptyWithin)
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
		return nil, errCodeReplaced
	}
	return r, err
}

// errCodeReplaced says a relay holds a version that replaced the code.
var errCodeReplaced = errors.New("this recovery code was replaced by a newer one: use the newest code")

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

// recoveryKey is the data key of r's epoch, wrapped for the recovery
// code, from the relay src or else from another relay r lists: one that
// was away when the key was last replaced holds only the old one.
func recoveryKey(ctx context.Context, ways *recoverWays, r *network.Roster, src network.Relay, code network.RecoveryCode) (network.DataKey, error) {
	rls := []network.Relay{src}
	for _, rl := range r.Relays {
		if !bytes.Equal(rl.Pin, src.Pin) {
			rls = append(rls, rl)
		}
	}
	var errs []error
	for _, rl := range rls {
		dk, err := recoveryKeyOn(ctx, ways, r, rl, code)
		if err == nil {
			return dk, nil
		}
		errs = append(errs, err)
	}
	return network.DataKey{}, errors.Join(errs...)
}

// recoveryKeyOn is recoveryKey from the relay rl only.
func recoveryKeyOn(ctx context.Context, ways *recoverWays, r *network.Roster, rl network.Relay, code network.RecoveryCode) (network.DataKey, error) {
	ctx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	c := ways.client(rl, code.AdminKey())
	defer c.Close()
	kp, err := c.Keys(ctx)
	if err != nil {
		return network.DataKey{}, fmt.Errorf("the relay at %s didn't hand over the data key: %w", rl.Where(), err)
	}
	i := slices.IndexFunc(kp.Keys, func(k relay.WrappedKeys) bool { return k.Epoch == r.Epoch })
	if i < 0 || len(kp.Keys[i].Recovery) == 0 {
		return network.DataKey{}, fmt.Errorf("the relay at %s holds no data key for the recovery code, so the config can't be opened", rl.Where())
	}
	dk, err := network.UnwrapDataKey(r, kp.Keys[i].Recovery, code.BoxKey())
	if err != nil {
		return network.DataKey{}, fmt.Errorf("the data key on the relay at %s doesn't open with the code: %w", rl.Where(), err)
	}
	return dk, nil
}

// errRelayNewer says a relay holds roster versions newer than those the
// recovery follows, or another version at their height.
var errRelayNewer = errors.New("the relay holds roster versions this recovery didn't see")

// errFarBehind says a relay holds a version older than those the
// recovery's chain holds, so it can't be caught up from it.
var errFarBehind = errors.New("the relay is further behind than the recovery reaches")

func putRecoveredKeys(ctx context.Context, dc *relay.NetworkClient, rl network.Relay, wk relay.WrappedKeys) error {
	if err := dc.PutKeys(ctx, wk); err != nil {
		return fmt.Errorf("the relay at %s took the roster but not the keys: %w", rl.Where(), err)
	}
	return nil
}

// catchUp is the push that takes the relay rc reaches from its newest
// version to sr: the versions of chain after its newest, up to r, then
// sr. It reads the relay to know its newest, and refuses with
// errRelayNewer when the relay holds versions after r, or a version
// chain holds otherwise.
func catchUp(ctx context.Context, rc *relay.NetworkClient, rl network.Relay, chain []network.SignedRoster,
	r *network.Roster, sr network.SignedRoster, vouch *network.RecoveryVouch) (relay.RosterPush, error) {
	pull, err := rc.Rosters(ctx, 0)
	if err != nil {
		return relay.RosterPush{}, relayWords(err, rl)
	}
	if len(pull.Rosters) == 0 {
		return relay.RosterPush{}, ErrEmptyRelay
	}
	top := pull.Rosters[len(pull.Rosters)-1]
	newest, err := top.Version()
	if err != nil {
		return relay.RosterPush{}, err
	}
	if newest > r.Version {
		return relay.RosterPush{}, fmt.Errorf("%w: it holds version %d, the recovery follows %d", errRelayNewer, newest, r.Version)
	}
	i := slices.IndexFunc(chain, func(s network.SignedRoster) bool {
		v, err := s.Version()
		return err == nil && v == newest
	})
	if i < 0 {
		return relay.RosterPush{}, fmt.Errorf("%w: it holds version %d, which the recovery's chain doesn't reach back to", errFarBehind, newest)
	}
	if !bytes.Equal(chain[i].Data, top.Data) {
		return relay.RosterPush{}, fmt.Errorf("%w: its version %d is another than the recovery's", errRelayNewer, newest)
	}
	var rosters []network.SignedRoster
	for _, s := range chain[i+1:] {
		if v, err := s.Version(); err == nil && v <= r.Version {
			rosters = append(rosters, s)
		}
	}
	rosters = append(rosters, sr)
	return relay.RosterPush{Base: newest, Rosters: rosters, Vouch: vouch}, nil
}

// holds reports whether the relay's newest roster is sr. The relay
// lets the old recovery key in no more once it takes a version that
// replaces it, and may cut the request that pushed it before it
// answers: the new device key then asks.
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

// holdsKnown is holds, and whether the relay answered at all: a relay
// that can't be asked neither holds nor lacks the roster, as far as
// anyone knows.
func holdsKnown(ctx context.Context, c *relay.NetworkClient, sr network.SignedRoster) (took, known bool) {
	p, err := c.Rosters(ctx, 0)
	if err != nil {
		return false, false
	}
	return len(p.Rosters) > 0 && bytes.Equal(p.Rosters[len(p.Rosters)-1].Data, sr.Data), true
}
