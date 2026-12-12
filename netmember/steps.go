package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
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
	// Admin is this kakel's admin key, kept in the secrets vault.
	Admin ed25519.PrivateKey
}

// Create makes a network with this kakel as its first admin: the first
// roster, this kakel's keys, the data key wrapped for it and for the
// recovery code, and the code. It keeps the roster, the code's vouch
// and the keys on the relay (the claim token lets it in the first time)
// and in the local copy. Nothing is left on disk when the relay refuses.
//
// The code is shown once, and is never written anywhere by kakel.
func Create(ctx context.Context, root string, req CreateRequest) (*Member, network.RecoveryCode, error) {
	var code network.RecoveryCode
	if len(req.Admin) != ed25519.PrivateKeySize {
		return nil, code, errors.New("an admin key is needed to make a network")
	}
	keys, err := NewKeys()
	if err != nil {
		return nil, code, err
	}
	if code, err = network.NewRecoveryCode(); err != nil {
		return nil, code, err
	}
	dk, err := network.NewDataKey()
	if err != nil {
		return nil, code, err
	}
	dev := keys.Line(network.RoleAdmin)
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
	sr, ro, err := network.Sign(r, req.Admin)
	if err != nil {
		return nil, code, err
	}
	vouch, err := code.Vouch(ro)
	if err != nil {
		return nil, code, err
	}
	wrapped, err := network.WrapForAll(ro, dk)
	if err != nil {
		return nil, code, err
	}
	m, err := start(root, Info{Network: ro.Network, Name: req.Name, Device: dev.ID, DeviceName: req.DeviceName,
		Role: network.RoleAdmin}, keys)
	if err != nil {
		return nil, code, err
	}
	fail := func(err error) (*Member, network.RecoveryCode, error) {
		m.abandon()
		return nil, network.RecoveryCode{}, err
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
	c := clientFor(req.Relay, keys.Device)
	defer c.Close()
	if _, err := c.PushRosters(ctx, relay.RosterPush{Rosters: []network.SignedRoster{sr},
		Vouch: &network.RecoveryVouch{Version: ro.Version, Sig: vouch}, Claim: req.Claim}); err != nil {
		return fail(relayWords(err, req.Relay))
	}
	if err := c.PutKeys(ctx, relay.KeysOf(ro.Epoch, wrapped)); err != nil {
		return fail(fmt.Errorf("the relay took the roster but not the keys: %w", err))
	}
	if err := m.settle(); err != nil {
		return fail(err)
	}
	// Its name goes to the others when it can; it is said again later.
	_ = m.PushName(ctx)
	return m, code, nil
}

// relayWords says a relay's refusal as a person reads it.
func relayWords(err error, rl network.Relay) error {
	var ref *relay.NetRefusedError
	if errors.As(err, &ref) {
		return fmt.Errorf("the relay at %s said no: %s", rl.Address, ref.Why)
	}
	return fmt.Errorf("couldn't reach a relay at %s with the fingerprint %s. Check the address, and the fingerprint the relay printed: %w",
		rl.Address, relay.Fingerprint(rl.Pin), err)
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
	c, err := m.Client()
	if err != nil {
		return Invited{}, err
	}
	defer c.Close()
	// Made on the newest roster, so the kakel joining trusts that one.
	if _, err := m.pullWith(ctx, c); err != nil {
		return Invited{}, err
	}
	r, err := m.Roster()
	if err != nil {
		return Invited{}, err
	}
	inv, err := network.NewInvite(r, role, InviteLasts, now)
	if err != nil {
		return Invited{}, err
	}
	if err := m.Store.AddInvite(inv); err != nil {
		return Invited{}, err
	}
	if err := c.OpenInvite(ctx, inv.EnrolKey().Public().(ed25519.PublicKey), time.Unix(inv.Expires, 0)); err != nil {
		return Invited{}, err
	}
	return Invited{Invite: inv, Link: relay.NetworkLink{Invite: inv.String(), Name: m.Info.Name}.String(), Made: now}, nil
}

// CloseInvite closes an invite on the relay: its key is let in no more.
func (m *Member) CloseInvite(ctx context.Context, id string) error {
	c, err := m.Client()
	if err != nil {
		return err
	}
	defer c.Close()
	return c.CloseInvite(ctx, id)
}

// Enrolment fetches the enrolment sent for the invite id and opens it,
// which uses the invite up. It is false while none has been sent.
func (m *Member) Enrolment(ctx context.Context, id string, now time.Time) (network.Enrolment, bool, error) {
	c, err := m.Client()
	if err != nil {
		return network.Enrolment{}, false, err
	}
	defer c.Close()
	sealed, err := c.Enrolment(ctx, id)
	if err != nil || len(sealed) == 0 {
		return network.Enrolment{}, false, err
	}
	e, err := m.Store.Enrol(id, sealed, now)
	if err != nil {
		return network.Enrolment{}, false, err
	}
	return e, true, nil
}

// Approve adds the kakel that sent e to the roster, signed with admin,
// this kakel's admin key, wraps the data key for it, and closes its
// invite. It is only ever called after the user compared fingerprints.
func (m *Member) Approve(ctx context.Context, e network.Enrolment, admin ed25519.PrivateKey) error {
	c, err := m.Client()
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := m.pullWith(ctx, c); err != nil {
		return err
	}
	r, err := m.Roster()
	if err != nil {
		return err
	}
	if !r.IsAdminKey(admin.Public().(ed25519.PublicKey)) {
		return errors.New("the admin key in your secrets is not one the roster names")
	}
	key, err := m.dataKey(r)
	if err != nil {
		return err
	}
	next := r.Next()
	if _, ok := r.Device(e.Device.ID); !ok {
		next.Devices = append(next.Devices, e.Device)
	}
	sr, nr, err := network.Sign(next, admin)
	if err != nil {
		return err
	}
	if _, err := c.PushRosters(ctx, relay.RosterPush{Base: r.Version, Rosters: []network.SignedRoster{sr}}); err != nil {
		return relayWords(err, r.Relays[0])
	}
	if err := m.Store.PutRoster(sr); err != nil {
		return err
	}
	box, err := network.WrapDataKey(nr, key, e.Device.BoxKey)
	if err != nil {
		return err
	}
	if err := c.PutKeys(ctx, relay.WrappedKeys{Epoch: nr.Epoch, Devices: map[string][]byte{e.Device.ID: box}}); err != nil {
		return fmt.Errorf("the kakel is in the roster, but the relay didn't keep its key: %w", err)
	}
	_ = c.CloseInvite(ctx, e.Invite)
	return nil
}

// Join starts joining the network an invite link is to: it checks the
// invite with the relay, makes this kakel's keys, keeps them, and sends
// them to the kakel that made the invite, through the relay. It then
// waits for approval: see Approved. A late or used invite is refused
// with a sentence saying which.
func Join(ctx context.Context, root, link, deviceName string, now time.Time) (*Member, error) {
	nl, err := parseLink(link)
	if err != nil {
		return nil, err
	}
	inv, err := network.ParseInvite(nl.Invite)
	if err != nil {
		return nil, inviteWords(err)
	}
	if inv.Expired(now) {
		return nil, inviteWords(network.ErrInviteExpired)
	}
	if len(inv.Relays) == 0 {
		return nil, errors.New("the invite names no relay")
	}
	if m, err := Find(root); err != nil || m != nil {
		if err == nil {
			err = ErrInNetwork
		}
		return nil, err
	}
	ic := clientFor(inv.Relays[0], inv.EnrolKey())
	defer ic.Close()
	pull, err := ic.Rosters(ctx, 0)
	if err != nil {
		return nil, joinWords(err, inv)
	}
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
	sealed, err := inv.Enrol(deviceName, dev, keys.Device)
	if err != nil {
		return nil, err
	}
	m, err := start(root, Info{Network: inv.Network, Name: nl.Name, Device: dev.ID, DeviceName: deviceName, Role: inv.Role,
		Joining: &Joining{Invite: inv.String(), Expires: inv.Expires}}, keys)
	if err != nil {
		return nil, err
	}
	if err := m.Store.StartRoster(first, trusted); err != nil {
		m.abandon()
		return nil, err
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

// joinWords says why the relay turned a join away.
func joinWords(err error, inv network.Invite) error {
	var ref *relay.NetRefusedError
	switch {
	case errors.As(err, &ref) && ref.Status == http.StatusConflict:
		return inviteWords(network.ErrInviteUsed)
	case errors.As(err, &ref) && ref.Status == http.StatusNotFound:
		return ErrInviteGone
	case inv.Expired(time.Now()):
		return inviteWords(network.ErrInviteExpired)
	}
	return fmt.Errorf("%w (%v)", ErrInviteGone, err)
}

// Joined reports whether this kakel is in the roster, and so in the
// network.
func (m *Member) Joined() bool { return m.Info.Joining == nil }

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
	c, err := m.Client()
	if err != nil {
		return false, err
	}
	defer c.Close()
	if _, err := m.pullWith(ctx, c); err != nil {
		var ref *relay.NetRefusedError
		if errors.As(err, &ref) {
			return false, err
		}
		// Not let in yet: not approved, or the relay is away.
		return false, nil
	}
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
	m.Info.Joining = nil
	if err := m.Save(); err != nil {
		return false, err
	}
	_ = m.PushName(ctx)
	return true, nil
}

// GaveUp reports whether a join has waited so long nobody will approve
// it: an hour past the invite's end.
func (m *Member) GaveUp(now time.Time) bool {
	j := m.Info.Joining
	return j != nil && now.After(time.Unix(j.Expires, 0).Add(time.Hour))
}

// RecoverRequest is what recovering a network takes.
type RecoverRequest struct {
	Relay      network.Relay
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
// The data key stays the one it was, so the config opens as it is; the
// old code can still read it until the key is next replaced (#355).
func Recover(ctx context.Context, root string, req RecoverRequest) (*Member, network.RecoveryCode, error) {
	var none network.RecoveryCode
	rc := clientFor(req.Relay, req.Code.AdminKey())
	defer rc.Close()
	pull, err := rc.Rosters(ctx, 0)
	if err != nil {
		return nil, none, fmt.Errorf("the relay at %s didn't let the recovery code in. Check the address, the fingerprint and the code: %w",
			req.Relay.Address, err)
	}
	if len(pull.Rosters) == 0 {
		return nil, none, ErrEmptyRelay
	}
	if pull.Vouch == nil {
		return nil, none, ErrNoVouch
	}
	// The chain starts at the version the code vouched for.
	var r *network.Roster
	err = ErrNoVouch
	for i := range pull.Rosters {
		if r, err = network.Recover(pull.Rosters[i:], pull.Vouch.Sig, req.Code); !errors.Is(err, network.ErrUntrusted) {
			break
		}
	}
	switch {
	case errors.Is(err, network.ErrUntrusted):
		return nil, none, ErrNoVouch
	case errors.Is(err, network.ErrCodeReplaced):
		return nil, none, errors.New("this recovery code was replaced by a newer one: use the newest code")
	}
	if err != nil {
		return nil, none, err
	}
	kp, err := rc.Keys(ctx)
	if err != nil {
		return nil, none, err
	}
	i := slices.IndexFunc(kp.Keys, func(k relay.WrappedKeys) bool { return k.Epoch == r.Epoch })
	if i < 0 || len(kp.Keys[i].Recovery) == 0 {
		return nil, none, errors.New("the relay holds no data key for the recovery code, so the config can't be opened")
	}
	dk, err := network.UnwrapDataKey(r, kp.Keys[i].Recovery, req.Code.BoxKey())
	if err != nil {
		return nil, none, fmt.Errorf("the data key on the relay doesn't open with the code: %w", err)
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
	next := r.Next()
	next.Devices = append(next.Devices, dev)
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
	m, err := start(root, Info{Network: nr.Network, Device: dev.ID, DeviceName: req.DeviceName, Role: network.RoleAdmin}, keys)
	if err != nil {
		return nil, none, err
	}
	fail := func(err error) (*Member, network.RecoveryCode, error) {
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
	dc := clientFor(req.Relay, keys.Device)
	defer dc.Close()
	if _, err := rc.PushRosters(ctx, relay.RosterPush{Base: r.Version, Rosters: []network.SignedRoster{sr},
		Vouch: &network.RecoveryVouch{Version: nr.Version, Sig: vouch}}); err != nil && !holds(ctx, dc, sr) {
		return fail(relayWords(err, req.Relay))
	}
	if err := dc.PutKeys(ctx, relay.KeysOf(nr.Epoch, wrapped)); err != nil {
		return fail(fmt.Errorf("the relay took the roster but not the keys: %w", err))
	}
	if err := m.settle(); err != nil {
		return fail(err)
	}
	_, _ = m.PullRecords(ctx, 0)
	_ = m.PushName(ctx)
	return m, code, nil
}

// holds reports whether the relay's newest roster is sr. The relay
// lets the old recovery key in no more once it takes a version that
// replaces it, and may cut the request that pushed it before it
// answers: the new device key then asks.
func holds(ctx context.Context, c *relay.NetworkClient, sr network.SignedRoster) bool {
	p, err := c.Rosters(ctx, 0)
	return err == nil && len(p.Rosters) > 0 && bytes.Equal(p.Rosters[len(p.Rosters)-1].Data, sr.Data)
}
