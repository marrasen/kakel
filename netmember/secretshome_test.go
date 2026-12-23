package netmember

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/marrasen/kakel/internal/newfile"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// errStopped is what a computer that stopped gets from its disk and its
// network.
var errStopped = errors.New("this computer stopped")

// stopper stops the computer with its files in dir before one of its writes or
// sends: that one and all after it don't happen. Every request but those with
// a key of others counts as its own, or, with a key given, only those with that.
type stopper struct {
	dir    string
	others []ed25519.PrivateKey
	key    ed25519.PrivateKey

	// how is what comes after left steps. With another than stopsDead only requests
	// are steps, lasts is how many fail, and the computer goes on.
	how   stopHow
	lasts int

	mu   sync.Mutex
	left int
	dead bool
}

// stopHow is a way that a computer runs into trouble.
type stopHow int

const (
	// stopsDead has the computer stop.
	stopsDead stopHow = iota
	// hubSilent has a request not reach the hub.
	hubSilent
	// hubLate has the hub do what it is asked, and the answer come too late.
	hubLate
)

func (h stopHow) String() string {
	return [...]string{"it stops", "the hub isn't reached", "the hub answers too late"}[h]
}

// stopped are the stoppers at work. Plays that run side by side each have their own,
// with a key.
var (
	stopNow sync.Mutex
	stopped = map[*stopper]bool{}
)

func init() {
	newfile.Step = func(path string) error {
		return stepOf(func(s *stopper) bool { return s.how == stopsDead && strings.HasPrefix(path, s.dir) })
	}
	relay.Sending = func(key ed25519.PrivateKey, _ string) error {
		return stepOf(func(s *stopper) bool { return s.how != hubLate && s.asked(key) })
	}
	relay.Answered = func(key ed25519.PrivateKey, _ string) error {
		return stepOf(func(s *stopper) bool { return s.how == hubLate && s.asked(key) })
	}
}

// asked reports whether a request with key counts.
func (s *stopper) asked(key ed25519.PrivateKey) bool {
	if s.key != nil {
		return s.key.Equal(key)
	}
	return !slices.ContainsFunc(s.others, func(k ed25519.PrivateKey) bool { return k.Equal(key) })
}

func stepOf(its func(s *stopper) bool) error {
	stopNow.Lock()
	defer stopNow.Unlock()
	for s := range stopped {
		if its(s) && s.step() {
			return errStopped
		}
	}
	return nil
}

// step counts one, and reports whether it is one that fails.
func (s *stopper) step() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.left--
	fails := s.left < 0 && (s.how == stopsDead || s.left >= -s.lasts)
	s.dead = s.dead || fails
	return fails
}

// stopAfter runs do, with the computer whose files are in dir stopped after n
// steps, and reports whether it was.
func stopAfter(dir string, n int, others []ed25519.PrivateKey, do func() error) (bool, error) {
	return (&stopper{dir: dir, others: others, left: n}).run(do)
}

// stopAtWrite is stopAfter for m, whose files are in dir, with only m's own
// requests as steps, so tests that run side by side don't stop each other.
func stopAtWrite(m *Member, dir string, n int, do func() error) (bool, error) {
	return (&stopper{dir: dir, key: m.Keys.Device, left: n}).run(do)
}

func (s *stopper) run(do func() error) (bool, error) {
	stopNow.Lock()
	stopped[s] = true
	stopNow.Unlock()
	err := do()
	stopNow.Lock()
	delete(stopped, s)
	stopNow.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dead, err
}

// secretsHome is a hubHome with a third laptop, where each has a vault key, and
// nobody syncs yet.
type secretsHome struct {
	*hubHome
	third  *Member
	admin3 ed25519.PrivateKey
	// has are the vault keys in each computer's store, the newest first.
	has map[*Member][]*ecdh.PrivateKey
	// admins are the admin keys the laptop made, and was its ID before.
	admins []ed25519.PrivateKey
	was    string
	// codes are the recovery codes that somebody has in hand.
	codes []network.RecoveryCode
	// used are the secrets keys that something may be sealed with.
	used []network.NumberedKey
}

func newSecretsHome(t *testing.T) *secretsHome {
	t.Helper()
	h := &secretsHome{hubHome: newHubHome(t), has: map[*Member][]*ecdh.PrivateKey{}}
	h.third, h.admin3 = joinAdmin(t, h.laptop, h.admin, "third")
	h.third.SetHubAt(h.oldAddr(), h.old.at)
	h.codes = []network.RecoveryCode{h.code}
	for _, m := range h.all() {
		h.has[m] = []*ecdh.PrivateKey{newVault(t)}
	}
	h.sync()
	return h
}

func newVault(t *testing.T) *ecdh.PrivateKey {
	t.Helper()
	k, err := network.NewVaultKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func (h *secretsHome) all() []*Member { return []*Member{h.laptop, h.desktop, h.third} }

// sync has all that are in the network sync.
func (h *secretsHome) sync() {
	h.t.Helper()
	for range 2 {
		for _, m := range h.all() {
			if c, err := m.Client(); err == nil {
				_, _, _ = m.Sync(ctxOf(h.t), c, 0)
				c.Close()
			}
		}
	}
}

// u is what m's open store gives.
func (h *secretsHome) u(m *Member) Unlocked {
	admin := map[*Member]ed25519.PrivateKey{h.laptop: h.admin, h.desktop: h.admin2, h.third: h.admin3}[m]
	return Unlocked{Admin: admin, Vault: h.has[m][0], Old: h.has[m][1:]}
}

// on turns syncing on at the laptop, and lets in those of who.
func (h *secretsHome) on(who ...*Member) {
	h.t.Helper()
	if err := h.laptop.TurnOnSecrets(ctxOf(h.t), h.u(h.laptop), h.laptop.SecretsNow()); err != nil {
		h.t.Fatal(err)
	}
	for _, m := range who {
		h.letIn(h.laptop, m)
	}
	h.sync()
	h.use()
}

// letIn has m ask, and by say yes.
func (h *secretsHome) letIn(by, m *Member) {
	h.t.Helper()
	// The page names who is let in, so this computer knows it.
	syncOK(h.t, m)
	_, err := m.AskSecrets(ctxOf(h.t), h.u(m), m.SecretsNow())
	h.must(err)
	vk, err := m.VaultKeyOf(h.u(m))
	h.must(err)
	h.must(by.GiveSecrets(ctxOf(h.t), h.u(by), m.Info.Device, vk))
	h.sync()
	_, err = m.MendSecrets(ctxOf(h.t), h.u(m))
	h.must(err)
}

// use notes the keys that a computer would seal with now.
func (h *secretsHome) use() {
	h.t.Helper()
	for _, m := range h.all() {
		ring, err := m.SecretsKeys(h.u(m))
		if err == nil && !slices.Contains(h.used, ring[0]) {
			h.used = append(h.used, ring[0])
		}
	}
}

// held are the newest versions of each computer and of the hub.
func (h *secretsHome) held() map[string]*network.Roster {
	h.t.Helper()
	out := map[string]*network.Roster{}
	for _, m := range h.all() {
		out[m.Info.DeviceName] = roster(h.t, m)
	}
	m := h.desktop
	if _, in := roster(h.t, h.laptop).Device(m.Info.Device); !in {
		m = h.laptop
	}
	c := m.clientAs(roster(h.t, m).Relays[0], m.Keys.Device)
	defer c.Close()
	p, err := c.Rosters(ctxOf(h.t), 0)
	if err != nil || len(p.Rosters) == 0 {
		h.t.Fatalf("the hub hands over %d versions: %v", len(p.Rosters), err)
	}
	r, err := openSigned(p.Rosters[len(p.Rosters)-1])
	if err != nil {
		h.t.Fatal(err)
	}
	out["the hub"] = r
	return out
}

// noLockout checks that no code or key that a version held names opens nothing:
// each opens the secrets key, and with it every one used before.
func (h *secretsHome) noLockout(when string) {
	h.t.Helper()
	codes := slices.Clone(h.codes)
	for _, m := range h.all() {
		if rot, ok := m.readRotation(); ok && rot.Code != "" {
			if c, err := network.ParseRecoveryCode(rot.Code); err == nil {
				codes = append(codes, c)
			}
		}
		if c, ok := m.NewCode(); ok {
			codes = append(codes, c)
		}
	}
	var vaults []*ecdh.PrivateKey
	for _, ks := range h.has {
		vaults = append(vaults, ks...)
	}
	for who, r := range h.held() {
		if r.Secrets == nil {
			continue
		}
		opens := func(what string, pub []byte, in []*ecdh.PrivateKey) {
			i := slices.IndexFunc(in, func(k *ecdh.PrivateKey) bool { return string(k.PublicKey().Bytes()) == string(pub) })
			if i < 0 {
				h.t.Errorf("%s: %s holds version %d, which names %s that nobody has", when, who, r.Version, what)
				return
			}
			if _, err := network.SecretsKeyOf(r, in[i]); err != nil {
				h.t.Errorf("%s: %s holds version %d, where %s opens nothing: %v", when, who, r.Version, what, err)
			}
			ring := network.SecretsKeysOf([]*network.Roster{r}, in[i])
			for _, k := range h.used {
				if k.Epoch <= r.Secrets.Epoch && !slices.Contains(ring, k) {
					h.t.Errorf("%s: %s holds version %d, where %s doesn't open key %d", when, who, r.Version, what, k.Epoch)
				}
			}
		}
		var boxes []*ecdh.PrivateKey
		for _, c := range codes {
			boxes = append(boxes, c.BoxKey())
		}
		opens("a recovery code", r.RecoveryBoxKey, boxes)
		for _, rd := range r.SecretsReaders() {
			opens("the vault key of "+rd.Device, rd.Vault.Key, vaults)
		}
	}
}

// reopen is the laptop started again.
func (h *secretsHome) reopen() { h.reopenOf(&h.laptop) }

// reopenOf is *of, the laptop, the desktop or the third, started again.
func (h *secretsHome) reopenOf(of **Member) {
	h.t.Helper()
	m, err := Open((*of).Dir)
	if err != nil {
		h.t.Fatal(err)
	}
	h.has[m] = h.has[*of]
	delete(h.has, *of)
	*of = m
}

// oldSheet uses the recovery sheet as an older kakel does, on the laptop. One of
// v0.12.2-beta.31 carries the secrets on as they are, and one of beta.32 leaves
// them out.
func (h *secretsHome) oldSheet(carries bool) {
	h.t.Helper()
	h.sheetAfter(roster(h.t, h.laptop), carries)
}

// sheetAfter is oldSheet, on a computer that holds cur: where the network went on
// since, that is another side, and the sheet's wins.
func (h *secretsHome) sheetAfter(cur *network.Roster, carries bool) {
	h.t.Helper()
	fresh, err := network.NewRecoveryCode()
	h.must(err)
	sr := signedBy(h.t, cur, h.code.AdminKey(), func(r *network.Roster) {
		r.RecoveryKey, r.RecoveryBoxKey = pubOfKey(fresh.AdminKey()), fresh.BoxKey().PublicKey().Bytes()
		if !carries {
			r.Secrets = nil
		}
	})
	sig, err := fresh.Vouch(opened(h.t, sr))
	h.must(err)
	// Whoever is in the network can hand it to the hub.
	m := h.all()[max(0, slices.IndexFunc(h.all(), func(m *Member) bool {
		d, in := cur.Device(m.Info.Device)
		return in && slices.Equal(d.DeviceKey, pubOfKey(m.Keys.Device))
	}))]
	c := m.clientAs(cur.Relays[0], m.Keys.Device)
	defer c.Close()
	h.must(paced(func() error {
		_, err := c.PushRosters(ctxOf(h.t), relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{sr},
			Vouch: &network.RecoveryVouch{Version: cur.Version + 1, Sig: sig}})
		return err
	}))
	h.code = fresh
	h.codes = append(h.codes, fresh)
}

// cutOff has the thief, who has the third laptop's admin key and isn't let in,
// take off all of who, start the synced secrets anew, and put them back, let in
// with lets. It returns the thief's key.
func (h *secretsHome) cutOff(who []*Member, lets bool) (key network.SecretsKey) {
	h.t.Helper()
	thief := h.third
	syncOK(h.t, thief)
	was := roster(h.t, thief)
	vk, err := thief.VaultKeyOf(h.u(thief))
	h.must(err)
	steps := []func(r *network.Roster) ed25519.PrivateKey{func(r *network.Roster) ed25519.PrivateKey {
		for _, m := range who {
			d, _ := was.Device(m.Info.Device)
			r.Drop(d.ID)
			dropAdmin(r, d.Admin)
		}
		r.DropSecretsReaders()
		return h.admin3
	}, func(r *network.Roster) ed25519.PrivateKey {
		key, err = network.NewSecrets(r, []network.SecretsReader{{Device: thief.Info.Device, Vault: vk}}, nil, 0)
		h.must(err)
		return h.admin3
	}}
	for _, m := range who {
		steps = append(steps, func(r *network.Roster) ed25519.PrivateKey {
			d, _ := was.Device(m.Info.Device)
			r.Devices, r.Admins = append(r.Devices, d), append(r.Admins, d.Admin)
			if line, in := was.Secrets.Reader(d.ID); in && lets {
				h.must(network.LetInSecrets(r, key, d.ID, line.Vault))
			}
			return h.admin3
		})
	}
	if took := h.thiefPush(thief, steps...); took != len(steps) {
		h.t.Fatalf("the rules take %d of the thief's %d versions", took, len(steps))
	}
	return key
}

// forget takes what m keeps of its user's yes to the synced secrets, as when its
// folder was put back from before.
func forget(m *Member) error {
	_, err := m.disagree()
	return err
}
