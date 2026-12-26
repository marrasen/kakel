package netmember

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"errors"
	"fmt"
	mrand "math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// secretsKinds are the networks that playSecretsThief plays: the laptop alone is
// let in, the desktop too, syncing was turned off again, and never was on.
const secretsKinds = 4

// secretsThief has a stolen laptop with its admin key, which was never let in to
// the synced secrets, and all that the roster ever said.
type secretsThief struct {
	h   *secretsHome
	rnd *mrand.Rand
	// keys are the admin keys they have: the stolen laptop's, and one of their
	// own. devices are the stolen laptop and another of their own, with vaults.
	keys    []ed25519.PrivateKey
	devices []Keys
	vaults  []*ecdh.PrivateKey
	// honest are the lines of the laptop and the desktop, lines those that let
	// them in, and blobs each secrets part there was.
	honest []network.Device
	lines  []network.SecretsReader
	blobs  []*network.Secrets
	// made are the secrets keys that they made, and old those they had when they
	// were let in, which they seal in theirs.
	made []network.NumberedKey
	old  network.SecretsRing
}

// id is the device ID of the thief's computer i.
func (th *secretsThief) id(i int) string {
	return th.devices[i].Line(network.RoleAdmin).ID
}

// vault is a vault key that the thief's computer i says is its own, with the
// admin key pub.
func (th *secretsThief) vault(i int, pub ed25519.PublicKey) network.VaultKey {
	vk, err := network.SignVaultKey(th.h.laptop.Info.Network, th.vaults[i].PublicKey(), pub, th.devices[i].Device)
	th.h.must(err)
	return vk
}

func pubOfKey(k ed25519.PrivateKey) ed25519.PublicKey { return k.Public().(ed25519.PublicKey) }

// saw takes in what r says, as anybody in the network can.
func (th *secretsThief) saw(r *network.Roster) {
	if r.Secrets == nil {
		return
	}
	c := *r.Secrets
	c.Readers = slices.Clone(c.Readers)
	th.blobs = append(th.blobs, &c)
	for _, rd := range c.Readers {
		if rd.Device != th.id(0) && rd.Device != th.id(1) {
			th.lines = append(th.lines, rd)
		}
	}
}

// edit changes one thing of r that may help them, and says what.
func (th *secretsThief) edit(r *network.Roster) string {
	rnd := th.rnd
	any := func(n int) int { return rnd.Intn(n) }
	who := th.honest[any(len(th.honest))]
	key := pubOfKey(th.keys[any(len(th.keys))])
	mine := any(len(th.devices))
	at := slices.IndexFunc(r.Devices, func(d network.Device) bool { return d.ID == who.ID })
	admit := func(k ed25519.PublicKey) {
		if len(k) > 0 && !r.IsAdminKey(k) {
			r.Admins = append(r.Admins, k)
		}
	}
	s := r.Secrets
	if s != nil {
		c := *s
		c.Readers = slices.Clone(c.Readers)
		s, r.Secrets = &c, &c
	}
	known := func() (network.SecretsKey, bool) {
		for _, k := range th.made {
			if s != nil && k.Epoch == s.Epoch && slices.Equal(k.Key.Check(), s.KeyCheck) {
				return k.Key, true
			}
		}
		return network.SecretsKey{}, false
	}
	// in lets a computer in, with the key when they have it, and junk when not.
	in := func(id string, vk network.VaultKey) {
		if k, ok := known(); ok && network.LetInSecrets(r, k, id, vk) == nil {
			return
		}
		s.Readers = slices.DeleteFunc(s.Readers, func(x network.SecretsReader) bool { return x.Device == id })
		s.Readers = append(s.Readers, network.SecretsReader{Device: id, Vault: vk, Box: []byte("junk")})
	}
	switch any(13) {
	case 0, 1:
		if at < 0 {
			return ""
		}
		r.Drop(who.ID)
		if any(4) > 0 {
			dropAdmin(r, who.Admin)
		}
		if any(2) == 0 {
			return "a computer off"
		}
		r.DropSecretsReaders()
		return "a computer off, its line too"
	case 2, 3:
		if at >= 0 {
			return ""
		}
		d := who
		what := "a computer back"
		if any(2) == 0 {
			d.Admin, what = key, "a computer back with the thief's admin key"
		}
		if any(8) == 0 {
			d.DeviceKey, what = pubOfKey(th.devices[mine].Device), what+" and device key"
		}
		admit(d.Admin)
		r.Devices = append(r.Devices, d)
		return what
	case 4:
		if at < 0 {
			return ""
		}
		if r.Devices[at].Admin = key; any(3) == 0 {
			r.Devices[at].Admin = nil
		}
		admit(r.Devices[at].Admin)
		return "a computer's admin key changed in place"
	case 5:
		if at < 0 {
			return ""
		}
		switch any(3) {
		case 0:
			r.Devices[at].DeviceKey = pubOfKey(th.devices[mine].Device)
		case 1:
			r.Devices[at].BoxKey = th.devices[mine].Box.PublicKey().Bytes()
		default:
			r.Devices[at].ID = network.NewID()
		}
		return "a computer's own keys or ID changed in place"
	case 6:
		if s == nil || len(th.lines) == 0 {
			return ""
		}
		l := th.lines[any(len(th.lines))]
		if any(8) == 0 {
			in(th.id(mine), l.Vault)
			return "another's vault key as the thief's"
		}
		if any(2) == 0 {
			// With its box too, which opens when the old secrets part is back.
			s.Readers = slices.DeleteFunc(s.Readers, func(x network.SecretsReader) bool { return x.Device == l.Device })
			s.Readers = append(s.Readers, l)
			return "a line from before"
		}
		in(l.Device, l.Vault)
		return "one let in with a vault key from before"
	case 7, 8:
		if s == nil {
			return ""
		}
		id := th.id(mine)
		if any(8) == 0 {
			id = who.ID
		}
		in(id, th.vault(mine, key))
		return "the thief let in"
	case 9, 10:
		readers := []network.SecretsReader{{Device: th.id(mine), Vault: th.vault(mine, key)}}
		if any(2) == 0 {
			readers = append(r.SecretsReaders(), readers...)
		}
		k, err := network.NewSecrets(r, readers, append(network.SecretsRing{{Epoch: 1, Key: network.SecretsKey{1}}}, th.old...), uint64(any(3)))
		if err != nil {
			return ""
		}
		th.made = append(th.made, network.NumberedKey{Epoch: r.Secrets.Epoch, Key: k})
		return "a new secrets key"
	case 11:
		if any(2) == 0 || len(th.blobs) == 0 {
			r.Secrets = nil
			return "no secrets"
		}
		c := *th.blobs[any(len(th.blobs))]
		c.Readers = slices.Clone(c.Readers)
		r.Secrets = &c
		if s == nil && any(3) > 0 {
			c.Readers = []network.SecretsReader{{Device: th.id(mine), Vault: th.vault(mine, key), Box: []byte("junk")}}
			return "the secrets as they were with the thief in alone"
		}
		return "the secrets as they were"
	default:
		if s == nil {
			return ""
		}
		r.DropSecretsReaders([]string{who.ID, th.id(mine)}[any(2)])
		r.Secrets.Due = any(3) > 0
		return "a line off"
	}
}

// next is a version after cur that the rules take, with one change or more of
// edit. False when none was found.
func (th *secretsThief) next(cur *network.Roster) (sr network.SignedRoster, now *network.Roster, what string, ok bool) {
	for range 60 {
		n := cur.Next()
		n.Devices, n.Admins = slices.Clone(n.Devices), slices.Clone(n.Admins)
		made := len(th.made)
		var did []string
		for range 1 + th.rnd.Intn(3) {
			if w := th.edit(&n); w != "" {
				did = append(did, w)
			}
		}
		with := th.rnd.Intn(len(th.keys))
		if len(did) > 0 && cur.IsAdminKey(pubOfKey(th.keys[with])) {
			if sr, _, err := network.Sign(n, th.keys[with]); err == nil {
				if now, err := network.Verify(cur, sr); err == nil && network.CheckOwn(cur, now, sr) == nil {
					return sr, now, fmt.Sprintf("%s, signed with key %d", strings.Join(did, " and "), with), true
				}
			}
		}
		th.made = th.made[:made]
	}
	return sr, nil, "", false
}

// paced runs do again for as long as the hub says that too much is asked of it at
// once, as the play asks much more than a thief has to.
func paced(do func() error) error {
	// Each wait is longer than the last: do may take many requests, and one that
	// starts over too early uses up what the hub gives in the meantime.
	for wait := 250 * time.Millisecond; wait < 20*time.Second; wait = wait * 3 / 2 {
		err := do()
		if err == nil || !strings.Contains(err.Error(), "too much asked") {
			return err
		}
		time.Sleep(wait)
	}
	return errors.New("the hub had too much asked of it for a minute")
}

// sync has each computer sync, the ones that are in the network.
func (th *secretsThief) sync() {
	for range 2 {
		for _, m := range th.h.all() {
			c, err := m.Client()
			if err != nil {
				continue
			}
			_ = paced(func() error { _, _, err := m.Sync(ctxOf(th.h.t), c, 0); return err })
			c.Close()
		}
	}
}

// playSecretsThief plays one network of the kind, where the thief signs what may
// let them in to the synced secrets, or have others seal with a key of theirs:
// always what the rules take, in many ways at no cost, and then one of them for
// the hub, one version at a time or all at once. The laptop and the desktop go on
// as their app does. At the end the laptop removes the thief with the sheet, and
// its secrets are sealed again.
func playSecretsThief(t *testing.T, rnd *mrand.Rand, kind int) {
	h := newSecretsHome(t)
	thief := h.third
	th := &secretsThief{h: h, rnd: rnd, keys: []ed25519.PrivateKey{h.admin3, adminKey(t)}, devices: []Keys{thief.Keys}, vaults: []*ecdh.PrivateKey{h.has[thief][0], newVault(t)}}
	own, err := NewKeys()
	h.must(err)
	th.devices = append(th.devices, own)
	honest := []*Member{h.laptop, h.desktop}
	for _, m := range honest {
		d, _ := roster(t, thief).Device(m.Info.Device)
		th.honest = append(th.honest, d)
	}
	var did []string
	fail := func(format string, args ...any) {
		t.Helper()
		t.Fatalf("kind %d: %s\nafter: %s", kind, fmt.Sprintf(format, args...), strings.Join(did, "\n       "))
	}
	// ours are the keys that the laptop and the desktop may have sealed with.
	var ours []network.NumberedKey
	seals := func() {
		t.Helper()
		for _, m := range honest {
			ring, err := m.SecretsKeys(h.u(m))
			if err != nil {
				continue
			}
			if slices.Contains(th.made, ring[0]) {
				fail("%s seals with a key that the thief made", m.Info.DeviceName)
			}
			if !slices.Contains(ours, ring[0]) {
				ours = append(ours, ring[0])
			}
		}
		_, rs, err := h.laptop.chain()
		h.must(err)
		for _, k := range network.SecretsKeysOf(rs, th.vaults...) {
			if slices.Contains(ours, k) {
				fail("the thief opens the key %d that others seal with", k.Epoch)
			}
		}
	}
	switch kind {
	case 0, 2:
		h.on()
	case 1:
		h.on(h.desktop)
	}
	seals()
	th.saw(roster(t, h.laptop))
	if kind == 2 {
		h.must(h.laptop.TurnOffSecrets(ctxOf(t), h.u(h.laptop)))
		h.sync()
	}
	// The thief's other laptop is in the network too, where its user let it in.
	h.thiefPush(thief, func(r *network.Roster) ed25519.PrivateKey {
		d := own.Line(network.RoleAdmin)
		d.Admin = pubOfKey(th.keys[1])
		r.Devices, r.Admins = append(r.Devices, d), append(r.Admins, d.Admin)
		return h.admin3
	})
	h.sync()
	// lets says that the thief has a line with a key that others may seal with.
	// That lets them in, unless nobody read in between: the rules can't tell that
	// an old secrets part came back then, with a box in it that opens nothing. So
	// those are for the others to refuse, and seals says whether they do.
	lets := func(r *network.Roster) bool {
		return r.Secrets != nil && slices.ContainsFunc(ours, func(k network.NumberedKey) bool { return slices.Equal(k.Key.Check(), r.Secrets.KeyCheck) }) &&
			slices.ContainsFunc(r.SecretsReaders(), func(rd network.SecretsReader) bool {
				return slices.ContainsFunc(th.vaults, func(v *ecdh.PrivateKey) bool { return slices.Equal(v.PublicKey().Bytes(), rd.Vault.Key) })
			})
	}
	// gapped says whether nobody read at some time since the laptop or the desktop
	// last made a key.
	gapped := func() bool {
		srs, rs, err := thief.chain()
		h.must(err)
		gap := true
		for i, r := range rs {
			own := slices.ContainsFunc([]ed25519.PrivateKey{h.admin, h.admin2}, func(k ed25519.PrivateKey) bool { return slices.Equal(pubOfKey(k), srs[i].Signer) })
			if own && r.Secrets != nil && (i == 0 || !sealOf(r).is(sealOf(rs[i-1]))) {
				gap = false
			}
			gap = gap || len(r.SecretsReaders()) == 0
		}
		return gap
	}
	putBack := false
	for range 3 {
		base, baseGap := roster(t, thief), gapped()
		var run []network.SignedRoster
		runPutBack := false
		var said []string
		for range 40 {
			made, lines, blobs := len(th.made), len(th.lines), len(th.blobs)
			at, rs, says := base, []network.SignedRoster(nil), []string(nil)
			gap, back := baseGap, false
			for range 2 + rnd.Intn(4) {
				sr, now, what, ok := th.next(at)
				if !ok {
					break
				}
				rs, says, at = append(rs, sr), append(says, what), now
				if back = lets(now); back && !gap {
					did = append(did, says...)
					fail("the rules let the thief in")
				}
				gap = gap || len(now.SecretsReaders()) == 0
				th.saw(now)
			}
			// The one for the hub is one that puts the laptop where it was, with a
			// key of the thief's, when there is one.
			_, reads := at.Secrets.Reader(h.laptop.Info.Device)
			// Or, in some, one that puts an old secrets part back with the thief in.
			if len(rs) > 0 && back && !runPutBack && rnd.Intn(2) == 0 {
				run, said, runPutBack = rs, says, true
			}
			if len(rs) > 0 && !runPutBack && (len(run) == 0 || reads && slices.ContainsFunc(th.made, func(k network.NumberedKey) bool { return slices.Equal(k.Key.Check(), at.Secrets.KeyCheck) })) {
				run, said = rs, says
			}
			// What isn't pushed, never was, but a key that was made is theirs.
			_, th.lines, th.blobs = made, th.lines[:lines], th.blobs[:blobs]
		}
		did, putBack = append(did, said...), putBack || runPutBack
		c := thief.clientAs(base.Relays[0], thief.Keys.Device)
		each := len(run)
		if rnd.Intn(2) == 0 {
			each = 1
		}
		for from := 0; from < len(run); from += each {
			push := relay.RosterPush{Base: base.Version + uint64(from), Rosters: run[from:min(from+each, len(run))]}
			if err := paced(func() error { _, err := c.PushRosters(ctxOf(t), push); return err }); err != nil {
				fail("the hub refuses what the rules take: %v", err)
			}
			th.sync()
			for _, m := range honest {
				th.saw(roster(t, m))
			}
			seals()
			for _, m := range honest {
				mended := false
				_ = paced(func() (err error) { mended, err = m.MendSecrets(ctxOf(t), h.u(m)); return err })
				if mended {
					th.sync()
				}
			}
			seals()
			if roster(t, thief).Version != base.Version+uint64(from+each) {
				// An honest computer signed a version too.
				break
			}
		}
		c.Close()
		did = append(did, "(the others sync)")
	}

	if putBack {
		t.Log("an old secrets part came back with the thief in it")
	}
	var look *SheetLook
	h.must(paced(func() error { l, err := h.laptop.Look(ctxOf(t), ""); look = &l; return err }))
	look.Drop(th.id(0), th.id(1))
	use := SheetUse{Look: *look, Code: h.code}
	vk, err := h.laptop.VaultKeyOf(h.u(h.laptop))
	h.must(err)
	use.LetIn = &vk
	// In half of them its secrets are locked: then its admin key isn't known.
	if rnd.Intn(2) == 0 {
		use.Admin = pubOfKey(h.admin)
	}
	// And then its vault key lets it in to nothing, where a thief put another admin
	// key in its line: its user goes on without the secrets.
	use.Nobody = use.Admin == nil
	if err := paced(func() error { _, err := h.laptop.UseSheet(ctxOf(t), use); return err }); err != nil {
		fail("the sheet doesn't win: %v", err)
	}
	line, _ := roster(t, h.laptop).Device(h.laptop.Info.Device)
	if !slices.Equal(line.Admin, pubOfKey(h.admin)) {
		// Its user removes it and invites it again.
		if _, err := h.laptop.AskSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow()); err == nil || errors.Is(err, ErrSecretsNew) {
			fail("with another admin key in its line the laptop isn't told: %v", err)
		}
		return
	}
	th.sync()
	h.must(paced(func() error { return h.laptop.TurnOnSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow()) }))
	ring, err := h.laptop.SecretsKeys(h.u(h.laptop))
	if err != nil {
		fail("after the sheet the laptop can't seal: %v", err)
	}
	if kind < 2 && !slices.Contains(ring, ours[0]) {
		fail("after the sheet what was sealed at first is lost")
	}
	seals()
}
