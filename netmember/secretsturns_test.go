package netmember

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"errors"
	"fmt"
	mrand "math/rand"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// turnsPlay plays what users do with the synced secrets, at random.
type turnsPlay struct {
	*secretsHome
	rnd *mrand.Rand
	did []string
}

func newTurnsPlay(t *testing.T, seed int64) *turnsPlay {
	return &turnsPlay{secretsHome: newSecretsHome(t), rnd: mrand.New(mrand.NewSource(seed))}
}

func (p *turnsPlay) fail(format string, args ...any) {
	p.t.Helper()
	p.t.Fatalf("%s\nafter: %s", fmt.Sprintf(format, args...), strings.Join(p.did, "\n       "))
}

// step does one thing, which is what says, and has all sync.
func (p *turnsPlay) step(what string, do func() error) error {
	p.t.Helper()
	err := paced(do)
	if err != nil {
		what += fmt.Sprintf(" (%.60s)", err)
	}
	p.did = append(p.did, what)
	p.syncs()
	return err
}

// syncs has each computer sync until all hold one version, as often as it takes: a
// hub has each wait that asks too much.
func (p *turnsPlay) syncs() {
	p.t.Helper()
	for range 3 {
		for _, m := range p.all() {
			if c, err := m.Client(); err == nil {
				_ = paced(func() error { _, _, err := m.Sync(ctxOf(p.t), c, 0); return err })
				c.Close()
			}
		}
		a := roster(p.t, p.laptop)
		if !slices.ContainsFunc(p.all(), func(m *Member) bool { return roster(p.t, m).Version != a.Version }) {
			return
		}
	}
}

// mends is MendSecrets, with a sync when it did something.
func (p *turnsPlay) mends(m *Member) error {
	did := false
	err := paced(func() (err error) { did, err = m.MendSecrets(ctxOf(p.t), p.u(m)); return err })
	if did {
		p.did = append(p.did, m.Info.DeviceName+" makes a new key")
		p.syncs()
	}
	return err
}

// playTurns has nobody but honest users: on three computers they turn syncing on
// and off, ask, say yes, replace keys, use the sheet, also an older kakel's, and
// lose what a computer keeps of the keys it agreed to. It follows by itself what
// each user said yes to, and checks that
//
//   - a computer is asked about the key there is only where another than its user
//     agreed to started the secrets anew, or what it keeps is gone;
//   - all that are let in seal with one key, which opens all they ever sealed;
//   - no number is used for two keys;
//   - the sheet ends nobody's access, but where its list says so, and that only
//     where somebody started anew.
func playTurns(t *testing.T, seed int64) (asked, ended int) {
	p := newTurnsPlay(t, seed)
	names := func(m *Member) string { return m.Info.DeviceName }
	// run counts the times that somebody started anew, sheetRun is the one that a
	// computer which agreed to nothing can tell was the user's, and yes is the one
	// that each computer's user agreed to last.
	run, sheetRun, yes := 0, 1, map[*Member]int{}
	// back are those that may turn it on again after it was turned off in one step.
	var back []*Member
	used := map[int][]network.NumberedKey{}
	var all []network.NumberedKey
	readers := func() (out []*Member) {
		r := roster(t, p.laptop)
		for _, m := range p.all() {
			if m.readsIn(r) {
				out = append(out, m)
			}
		}
		return out
	}
	starts := func(m *Member) {
		if !slices.Contains(back, m) {
			run++
		}
		back, yes[m] = nil, run
	}
	settle := func() {
		t.Helper()
		in := readers()
		for _, m := range in {
			err := p.mends(m)
			if errors.Is(err, ErrSecretsNew) {
				if yes[m] == run {
					p.fail("%s is asked about a key that its user agreed to", names(m))
				}
				asked++
				if err := p.step("a yes on "+names(m), func() error { return m.AgreeSecrets(ctxOf(t), p.u(m)) }); err != nil {
					p.fail("the yes: %v", err)
				}
			} else if err != nil {
				p.fail("%s makes the key that is due: %v", names(m), err)
			}
			yes[m] = run
		}
		var now network.NumberedKey
		for i, m := range in {
			ring, err := p.ringOf(m)
			if err != nil {
				p.fail("%s can't seal: %v", names(m), err)
			}
			if i == 0 {
				now = ring[0]
			} else if ring[0] != now {
				p.fail("%s seals with key %d, and %s with %d", names(m), ring[0].Epoch, names(in[0]), now.Epoch)
			}
			for _, k := range used[run] {
				if !slices.Contains(ring, k) {
					p.fail("%s can't open the key %d from before", names(m), k.Epoch)
				}
			}
		}
		if len(in) > 0 && !slices.Contains(all, now) {
			if slices.ContainsFunc(all, func(k network.NumberedKey) bool { return k.Epoch == now.Epoch }) {
				p.fail("the number %d is used again", now.Epoch)
			}
			used[run], all = append(used[run], now), append(all, now)
		}
	}
	for len(p.did) < 22 {
		m := p.all()[p.rnd.Intn(3)]
		in := readers()
		here := slices.Contains(in, m)
		was := roster(t, p.laptop)
		switch p.rnd.Intn(12) {
		case 0, 1, 2:
			if here {
				continue
			}
			if len(in) == 0 {
				if err := p.step("on at "+names(m), func() error { return m.TurnOnSecrets(ctxOf(t), p.u(m)) }); err != nil {
					p.fail("%v", err)
				}
				starts(m)
				break
			}
			if err := p.step(names(m)+" asks", func() error { _, err := m.AskSecrets(ctxOf(t), p.u(m)); return err }); err != nil {
				p.fail("%v", err)
			}
			yes[m] = run
		case 3, 4, 5, 6:
			if len(in) == 0 {
				continue
			}
			by := in[p.rnd.Intn(len(in))]
			for _, a := range by.SecretsAsks() {
				if err := p.step(names(by)+" says yes to one", func() error { return by.GiveSecrets(ctxOf(t), p.u(by), a.Device, a.Vault) }); err != nil {
					p.fail("%v", err)
				}
			}
		case 7, 8:
			if !here {
				continue
			}
			if err := p.step("off at "+names(m), func() error { return m.TurnOffSecrets(ctxOf(t), p.u(m)) }); err != nil {
				p.fail("%v", err)
			}
			if yes[m] = -1; len(in) == 1 {
				back = in
			}
		case 9:
			if p.rnd.Intn(2) == 0 {
				p.did = append(p.did, names(m)+" forgets what it agreed to")
				m.Change(func(i *Info) { i.SecretsAgreed = nil })
				p.must(m.Save())
				yes[m] = -1
				break
			}
			admin, vault := adminKey(t), newVault(t)
			if err := p.step("new keys for "+names(m), func() error {
				took, err := m.ReplaceKeysWith(ctxOf(t), KeyReplacement{Unlocked: p.u(m), Admin: admin, AdminItem: "a", Vault: vault, VaultItem: "v"})
				if took {
					*map[*Member]*ed25519.PrivateKey{p.laptop: &p.admin, p.desktop: &p.admin2, p.third: &p.admin3}[m] = admin
					p.has[m] = append([]*ecdh.PrivateKey{vault}, p.has[m]...)
				}
				return err
			}); err != nil {
				p.fail("%v", err)
			}
			back = slices.DeleteFunc(back, func(x *Member) bool { return x == m })
		case 10:
			carries := p.rnd.Intn(2) == 0
			_ = p.step(fmt.Sprintf("an older kakel's sheet, which carries the secrets on: %v", carries), func() error { p.oldSheet(carries); return nil })
			if !carries && was.Secrets != nil {
				back = in
			}
		case 11:
			var look *SheetLook
			p.must(paced(func() error { l, err := m.Look(ctxOf(t), ""); look = &l; return err }))
			use := SheetUse{Look: *look, Code: p.code}
			opens := p.rnd.Intn(2) == 0
			if u := p.u(m); opens {
				use.Admin, use.Vaults, use.IfNobody = m.ownAdmin(u.Admin), u.vaults(), m.ownVault(u)
			}
			if err := p.step(fmt.Sprintf("the sheet at %s, unlocked: %v", names(m), opens), func() error {
				out, err := m.UseSheet(ctxOf(t), use)
				if err == nil {
					p.code = out.Code
				}
				return err
			}); err != nil {
				p.fail("%v", err)
			}
			if was.Secrets == nil {
				break
			}
			after, kept := readers(), 0
			for _, x := range in {
				w, still := look.Row(x.Info.Device), slices.Contains(after, x)
				if w.Secrets == w.SecretsEnd {
					p.fail("the list says of %s that it may open the secrets %v, and loses them %v", names(x), w.Secrets, w.SecretsEnd)
				}
				if w.Secrets {
					kept++
				} else {
					ended++
				}
				if w.SecretsEnd && (run == sheetRun || yes[m] == run) {
					p.fail("the sheet ends the access of %s, though its user let it in", names(x))
				}
				if still != w.Secrets && !(x == m && kept == 0 && opens) {
					p.fail("the list says that %s may open the secrets %v, and after it that is %v", names(x), w.Secrets, still)
				}
			}
			if kept > 0 {
				for x, r := range yes {
					if r >= 0 {
						yes[x] = run
					}
				}
			} else if len(after) > 0 {
				run++
				yes[m] = run
			}
			if len(after) > 0 {
				sheetRun = run
			}
		}
		settle()
	}
	t.Logf("%d questions, %d ended: %s", asked, ended, strings.Join(p.did, "\n       "))
	return asked, ended
}

const (
	turnsSeedEnv = "KAKEL_TURNS_SEED"
	turnsRunsEnv = "KAKEL_TURNS_RUNS"
)

// eachTurns runs play with a few seeds, or as the environment says.
func eachTurns(t *testing.T, play func(t *testing.T, seed int64)) {
	seed, runs := time.Now().UnixNano(), 4
	for _, e := range []struct {
		env string
		set func(n int64)
	}{{turnsSeedEnv, func(n int64) { seed = n }}, {turnsRunsEnv, func(n int64) { runs = int(n) }}} {
		if s := os.Getenv(e.env); s != "" {
			n, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			e.set(n)
		}
	}
	// Each waits much for its hub, so they play side by side.
	t.Run("play", func(t *testing.T) {
		for i := range runs {
			seed := seed + int64(i)
			t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) {
				t.Parallel()
				defer func() {
					if t.Failed() {
						t.Logf("play it again with %s=%d %s=1", turnsSeedEnv, seed, turnsRunsEnv)
					}
				}()
				play(t, seed)
			})
		}
	})
}

func TestWhateverTheUsersTurnOnAndOff(t *testing.T) {
	var asked, ended atomic.Int64
	eachTurns(t, func(t *testing.T, seed int64) {
		a, e := playTurns(t, seed)
		asked.Add(int64(a))
		ended.Add(int64(e))
	})
	t.Logf("%d questions, and the sheet ended the access of %d", asked.Load(), ended.Load())
}

// playStolen has a third computer that was let in, and had its store open, whose
// user turned syncing off there before it was stolen. The thief has its admin key,
// its vault key and all the keys up to then, and a laptop of their own in the
// network with another admin key. They sign what the rules take, at random, and
// now and then start anew with the old keys sealed in theirs. The user goes on
// meanwhile, as in playTurns, and doesn't know of the thief, but says yes only to
// computers of their own, and unticks in the sheet's list any other that it says
// may open the secrets.
//
// Never does an honest computer seal with a key that the thief made or opens. At
// the end the thief is removed, with the admin key alone or with the sheet, and
// the user gets both computers going again, with nothing lost.
func playStolen(t *testing.T, seed int64) (sealed int) {
	p := newTurnsPlay(t, seed)
	rnd, thief := p.rnd, p.third
	honest := []*Member{p.laptop, p.desktop}
	two := rnd.Intn(2) == 0
	if two {
		p.on(p.desktop, p.third)
	} else {
		p.on(p.third)
	}
	first := p.seals(p.laptop)
	p.must(thief.TurnOffSecrets(ctxOf(t), p.u(thief)))
	p.did = append(p.did, fmt.Sprintf("off at the third, the desktop let in: %v", two))
	if rnd.Intn(3) == 0 {
		p.syncs()
		_, err := p.laptop.MendSecrets(ctxOf(t), p.u(p.laptop))
		p.must(err)
		p.did = append(p.did, "the key that is due was made")
	}
	p.syncs()
	own, err := NewKeys()
	p.must(err)
	th := &secretsThief{h: p.secretsHome, rnd: rnd, keys: []ed25519.PrivateKey{p.admin3, adminKey(t)}, devices: []Keys{thief.Keys, own},
		vaults: []*ecdh.PrivateKey{p.has[thief][0], newVault(t)}}
	for _, m := range honest {
		d, _ := roster(t, thief).Device(m.Info.Device)
		th.honest = append(th.honest, d)
	}
	_, rs, err := thief.chain()
	p.must(err)
	for _, r := range rs {
		th.saw(r)
	}
	th.old = network.SecretsKeysOf(rs, th.vaults...)
	if !slices.Contains(th.old, first) {
		t.Fatal("the thief doesn't have the key from before")
	}
	p.thiefPush(thief, func(r *network.Roster) ed25519.PrivateKey {
		d := own.Line(network.RoleAdmin)
		d.Admin = pubOfKey(th.keys[1])
		r.Devices, r.Admins = append(r.Devices, d), append(r.Admins, d.Admin)
		return p.admin3
	})
	p.syncs()
	theirs := func(id string) bool { return id == th.id(0) || id == th.id(1) }
	var ours []network.NumberedKey
	check := func() {
		t.Helper()
		for _, m := range honest {
			ring, err := p.ringOf(m)
			if err != nil {
				continue
			}
			if slices.Contains(th.made, ring[0]) || slices.Contains(th.old, ring[0]) {
				p.fail("%s seals with the key %d, which the thief has", m.Info.DeviceName, ring[0].Epoch)
			}
			if !slices.Contains(ours, ring[0]) {
				ours = append(ours, ring[0])
			}
		}
		for _, m := range p.all() {
			_, rs, err := m.chain()
			p.must(err)
			for _, k := range network.SecretsKeysOf(rs, th.vaults...) {
				if slices.Contains(ours, k) {
					p.fail("the thief opens the key %d that others seal with", k.Epoch)
				}
			}
		}
	}
	// theirsRead says that a computer which isn't the user's may open the secrets.
	theirsRead := func(m *Member) bool { return slices.ContainsFunc(m.SecretsNow().Readers, theirs) }
	in := func(m *Member) bool { _, in := roster(t, p.laptop).Device(m.Info.Device); return in }
	// goes is one thing that the user does on m.
	goes := func(m *Member, eager bool) {
		name := m.Info.DeviceName
		err := p.mends(m)
		now := m.SecretsNow()
		switch {
		case !in(m):
		case theirsRead(m):
			// They look at who may open them, and say yes to nothing.
		case errors.Is(err, ErrSecretsNew):
			_ = p.step("a yes on "+name, func() error { return m.AgreeSecrets(ctxOf(t), p.u(m)) })
		case !now.On:
			if eager || rnd.Intn(2) == 0 {
				_ = p.step("on at "+name, func() error { return m.TurnOnSecrets(ctxOf(t), p.u(m)) })
			}
		case !now.Here:
			if m.Told().SecretsAsk == nil && (eager || rnd.Intn(2) == 0) {
				_ = p.step(name+" asks", func() error { _, err := m.AskSecrets(ctxOf(t), p.u(m)); return err })
			}
		case !eager && rnd.Intn(5) == 0:
			_ = p.step("off at "+name, func() error { return m.TurnOffSecrets(ctxOf(t), p.u(m)) })
		default:
			for _, a := range m.SecretsAsks() {
				if !theirs(a.Device) {
					_ = p.step(name+" says yes to one", func() error { return m.GiveSecrets(ctxOf(t), p.u(m), a.Device, a.Vault) })
				}
			}
		}
		check()
	}
	sheet := func(m *Member, all bool) bool {
		var look *SheetLook
		p.must(paced(func() error { l, err := m.Look(ctxOf(t), ""); look = &l; return err }))
		for i := range look.Rows {
			w := &look.Rows[i]
			if theirs(w.ID) && (all || w.Secrets) {
				look.Drop(w.ID)
			}
			if w.ID == p.laptop.Info.Device || w.ID == p.desktop.Info.Device {
				w.Keep = w.Keep || !w.Invite
			}
		}
		use := SheetUse{Look: *look, Code: p.code}
		u := p.u(m)
		use.Admin, use.Vaults, use.IfNobody = m.ownAdmin(u.Admin), u.vaults(), m.ownVault(u)
		return p.step(fmt.Sprintf("the sheet at %s, and the thief removed: %v", m.Info.DeviceName, all), func() error {
			out, err := m.UseSheet(ctxOf(t), use)
			if err == nil {
				p.code = out.Code
			}
			return err
		}) == nil
	}
	check()
	for range 5 {
		// The thief's turn.
		if cur := roster(t, thief); in(thief) {
			var run []network.SignedRoster
			var said []string
			at := cur
			add := func(what string, key ed25519.PrivateKey, edit func(r *network.Roster)) bool {
				n := at.Next()
				n.Devices, n.Admins = slices.Clone(n.Devices), slices.Clone(n.Admins)
				edit(&n)
				if sr, _, err := network.Sign(n, key); err == nil {
					if now, err := network.Verify(at, sr); err == nil && network.CheckOwn(at, now, sr) == nil {
						run, said, at = append(run, sr), append(said, what), now
						return true
					}
				}
				return false
			}
			if rnd.Intn(2) == 0 {
				// All that are let in go, and come back, with keys that have the old
				// ones in them.
				var off []network.SecretsReader
				var lines []network.Device
				add("all that are let in off", p.admin3, func(r *network.Roster) {
					for _, rd := range r.SecretsReaders() {
						if d, is := r.Device(rd.Device); is && !theirs(d.ID) {
							off, lines = append(off, rd), append(lines, d)
							r.Drop(d.ID)
							dropAdmin(r, d.Admin)
						}
					}
					r.DropSecretsReaders()
				})
				var key network.SecretsKey
				makes := func(readers func(r *network.Roster) []network.SecretsReader) func(r *network.Roster) {
					return func(r *network.Roster) {
						k, err := network.NewSecrets(r, readers(r), th.old, uint64(rnd.Intn(4)))
						if err == nil {
							key = k
							th.made = append(th.made, network.NumberedKey{Epoch: r.Secrets.Epoch, Key: k})
						}
					}
				}
				me := network.SecretsReader{Device: th.id(0), Vault: th.vault(0, pubOfKey(p.admin3))}
				add("the thief starts anew, with the old keys", p.admin3, makes(func(*network.Roster) []network.SecretsReader { return []network.SecretsReader{me} }))
				for i, d := range lines {
					add("one put back and let in", p.admin3, func(r *network.Roster) {
						r.Devices, r.Admins = append(r.Devices, d), append(r.Admins, d.Admin)
						_ = network.LetInSecrets(r, key, d.ID, off[i].Vault)
					})
				}
				if rnd.Intn(2) == 0 {
					add("one more key", p.admin3, makes(func(r *network.Roster) []network.SecretsReader { return r.SecretsReaders() }))
				}
				if rnd.Intn(3) == 0 {
					add("the thief off the secrets", p.admin3, func(r *network.Roster) { r.DropSecretsReaders(th.id(0)) })
				}
			}
			for range rnd.Intn(4) {
				if sr, now, what, ok := th.next(at); ok {
					run, said, at = append(run, sr), append(said, what), now
					th.saw(now)
				}
			}
			if len(run) > 0 {
				c := thief.clientAs(cur.Relays[0], thief.Keys.Device)
				err := paced(func() error {
					_, err := c.PushRosters(ctxOf(t), relay.RosterPush{Base: cur.Version, Rosters: run})
					return err
				})
				c.Close()
				p.did = append(p.did, said...)
				if err != nil {
					p.did = append(p.did, fmt.Sprintf("(the hub says %v)", err))
				}
			}
			p.syncs()
			check()
		}
		for range 1 + rnd.Intn(3) {
			goes(honest[rnd.Intn(2)], false)
		}
		if rnd.Intn(6) == 0 {
			sheet(honest[rnd.Intn(2)], false)
			check()
		}
	}

	// The thief is removed: with the admin key, where that is enough, and else with
	// the sheet.
	byKey := rnd.Intn(2) == 0 && in(p.laptop) && in(p.desktop)
	if byKey {
		r := roster(t, p.laptop)
		for _, m := range honest {
			d, _ := r.Device(m.Info.Device)
			byKey = byKey && slices.Equal(d.Admin, pubOfKey(p.u(m).Admin)) && slices.Equal(d.DeviceKey, pubOfKey(m.Keys.Device))
		}
	}
	for i := range 2 {
		if _, is := roster(t, p.laptop).Device(th.id(i)); byKey && is {
			byKey = p.step("the thief removed with the admin key", func() error {
				u := p.u(p.laptop)
				_, err := p.laptop.Remove(ctxOf(t), RemoveRequest{Device: th.id(i), Admin: u.Admin, Vault: u.Vault})
				return err
			}) == nil
		}
	}
	if !byKey && !sheet(p.laptop, true) {
		p.fail("the sheet doesn't win")
	}
	check()
	left := honest
	for _, m := range honest {
		r := roster(t, p.laptop)
		d, is := r.Device(m.Info.Device)
		if !is || !slices.Equal(d.Admin, pubOfKey(p.u(m).Admin)) || !slices.Equal(d.DeviceKey, pubOfKey(m.Keys.Device)) || !slices.Equal(d.BoxKey, m.Keys.Box.PublicKey().Bytes()) {
			// It needs a new invite, as its row said.
			left = slices.DeleteFunc(slices.Clone(left), func(x *Member) bool { return x == m })
		}
	}
	for range 8 {
		for _, m := range left {
			goes(m, true)
		}
	}
	t.Logf("%d keys sealed with, %d made by the thief: %s", len(ours), len(th.made), strings.Join(p.did, "\n       "))
	if len(left) == 0 {
		return len(ours)
	}
	var now network.NumberedKey
	for i, m := range left {
		ring, err := p.ringOf(m)
		if err != nil {
			p.fail("with the thief gone %s can't seal: %v (%+v)", m.Info.DeviceName, err, m.SecretsNow())
		}
		if i > 0 && ring[0] != now {
			p.fail("with the thief gone the two seal with two keys")
		}
		if now = ring[0]; m == p.laptop && !slices.Contains(ring, first) {
			p.fail("the laptop lost what was sealed at first")
		}
	}
	return len(ours)
}

func TestWhateverAThiefWhoHadTheSecretsDoes(t *testing.T) {
	var sealed atomic.Int64
	eachTurns(t, func(t *testing.T, seed int64) { sealed.Add(int64(playStolen(t, seed))) })
	t.Logf("%d keys were sealed with", sealed.Load())
}
