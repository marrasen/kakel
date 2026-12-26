package netmember

import (
	"bytes"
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

// turnsPlay plays what users do with the synced secrets, at random, on three laptops,
// with a server beside them. A computer is named by its place: 0 is the laptop, 1 the
// desktop, and 2 the third, as each may stop and be started again.
type turnsPlay struct {
	*secretsHome
	rnd *mrand.Rand
	did []string
	box *Member
	// hub is the computer that took the hub over, -1 for none, and at is where the
	// hub answers.
	hub int
	// stops counts the times that a computer ran into trouble, which is one in often of
	// what users do, and with calm none does any more.
	stops, often int
	calm         bool
}

func newTurnsPlay(t *testing.T, seed int64) *turnsPlay {
	p := &turnsPlay{secretsHome: newSecretsHome(t), rnd: mrand.New(mrand.NewSource(seed)), hub: -1, often: 4}
	p.box = join(t, p.laptop, p.admin, network.RoleServer, "box")
	p.box.SetHubAt(p.oldAddr(), p.old.at)
	p.syncs()
	return p
}

func (p *turnsPlay) fail(format string, args ...any) {
	p.t.Helper()
	p.t.Fatalf("%s\nafter: %s", fmt.Sprintf(format, args...), strings.Join(p.did, "\n       "))
}

// place is where the computer i is kept.
func (p *turnsPlay) place(i int) **Member {
	return []**Member{&p.laptop, &p.desktop, &p.third}[i]
}

func (p *turnsPlay) at(i int) *Member { return *p.place(i) }

func (p *turnsPlay) name(i int) string { return p.at(i).Info.DeviceName }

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

// user is step for something that a user does on the computer i. Now and then it runs
// into trouble, which comes after some of its writes and requests: it stops there, and
// is started again, so that the hub may have taken what it never heard of, or it may
// have kept what the hub never got; or its next requests don't reach the hub; or the
// hub answers them too late.
func (p *turnsPlay) user(i int, what string, do func(m *Member) error) (trouble bool, err error) {
	p.t.Helper()
	if what += " at " + p.name(i); p.calm || p.rnd.Intn(p.often) > 0 {
		return false, p.step(what, func() error { return do(p.at(i)) })
	}
	m, n := p.at(i), p.rnd.Intn(10)
	s := &stopper{dir: m.Dir, key: m.Keys.Device, left: n, how: []stopHow{stopsDead, hubSilent, hubLate}[p.rnd.Intn(3)], lasts: 1 + p.rnd.Intn(4)}
	trouble, err = s.run(func() error { return paced(func() error { return do(m) }) })
	if trouble {
		p.stops++
		what += fmt.Sprintf(", and after %d steps %s", n, s.how)
	}
	if trouble && s.how == stopsDead {
		p.reopenOf(p.place(i))
	} else if err != nil {
		what += fmt.Sprintf(" (%.60s)", err)
	}
	p.did = append(p.did, what)
	p.syncs()
	return trouble, err
}

// syncs has each computer sync until all hold one version, as often as it takes: a
// hub has each wait that asks too much.
func (p *turnsPlay) syncs() {
	p.t.Helper()
	for range 4 {
		again := false
		for _, m := range append(p.all(), p.box) {
			if c, err := m.Client(); err == nil {
				_ = paced(func() error { _, _, err := m.Sync(ctxOf(p.t), c, 0); return err })
				if p.stops > 0 || p.calm {
					// Who was put back, or a sheet that stopped, may lack the data key.
					_ = paced(func() error { did, err := m.MendKeysOn(ctxOf(p.t), c); again = again || did; return err })
				}
				c.Close()
			}
		}
		a := roster(p.t, p.laptop)
		if !again && !slices.ContainsFunc(append(p.all(), p.box), func(m *Member) bool { return roster(p.t, m).Version != a.Version || !p.hasData(m, a) }) {
			return
		}
	}
}

// hasData reports whether m has the key to the network's records as of r, or won't get
// it.
func (p *turnsPlay) hasData(m *Member, r *network.Roster) bool {
	d, in := r.Device(m.Info.Device)
	_, err := m.dataKey(r)
	return err == nil || !in || !network.ReadsData(d) || !slices.Equal(d.DeviceKey, pubOfKey(m.Keys.Device))
}

// mends is MendSecrets, with a sync when it did something.
func (p *turnsPlay) mends(i int) error {
	did, m := false, p.at(i)
	err := paced(func() (err error) { did, err = m.MendSecrets(ctxOf(p.t), p.u(m)); return err })
	if did {
		p.did = append(p.did, p.name(i)+" makes a new key")
		p.syncs()
	}
	return err
}

// looks is the sheet's list, made at m.
func (p *turnsPlay) looks(m *Member) *SheetLook {
	p.t.Helper()
	var look SheetLook
	p.must(paced(func() (err error) { look, err = m.Look(ctxOf(p.t), ""); return err }))
	return &look
}

// codeNow takes the recovery code that the roster names now, from what the
// computers keep, where it isn't the one in hand, and reports whether it is another.
// It is never lost.
func (p *turnsPlay) codeNow(given network.RecoveryCode) bool {
	p.t.Helper()
	// One that is removed holds an older one.
	r := roster(p.t, p.box)
	names := func(c network.RecoveryCode) bool { return bytes.Equal(pubOfKey(c.AdminKey()), r.RecoveryKey) }
	if names(p.code) {
		return false
	}
	all := []network.RecoveryCode{given}
	for _, m := range append(p.all(), p.box) {
		if rot, ok := m.readRotation(); ok && rot.Code != "" {
			if c, err := network.ParseRecoveryCode(rot.Code); err == nil {
				all = append(all, c)
			}
		}
		if c, ok := m.NewCode(); ok {
			all = append(all, c)
		}
	}
	for _, c := range all {
		if c != (network.RecoveryCode{}) && names(c) {
			p.code = c
			return true
		}
	}
	p.fail("nobody has the recovery code that the roster names")
	return false
}

// sheet uses the recovery sheet on the computer i, with the list look, where opens
// says whether its secrets are open. With takes that computer takes the hub over in
// the same step, as the hub there was is gone. It reports whether the sheet counts.
func (p *turnsPlay) sheet(i int, what string, look *SheetLook, opens, takes bool) (bool, error) {
	p.t.Helper()
	u := Unlocked{}
	if opens {
		u = p.u(p.at(i))
	}
	what = fmt.Sprintf("the sheet%s, unlocked: %v,", what, opens)
	var given network.RecoveryCode
	if takes {
		m, port, addr := p.at(i), roster(p.t, p.at(i)).Relays[0].Hub.Port, p.oldAddr()
		_ = p.old.srv.Close()
		o := hubOf(p.t, m)
		o.gather(port)
		p.hub = i
		p.did = append(p.did, what+" for the hub at "+p.name(i))
		if err := paced(func() error {
			return m.TakeOverHub(ctxOf(p.t), TakeOverHub{Old: addr, Hub: o.entry(port), Code: &p.code, Look: look, Admin: u.Admin, Vault: u.Vault, OldVaults: u.Old, Nobody: !opens})
		}); err != nil {
			p.fail("the hub isn't taken over: %v", err)
		}
		given, _ = m.NewCode()
		o.found(p.old.at[0])
		for _, x := range append(p.all(), p.box) {
			if x != m {
				_, _ = x.AskNewHubs(ctxOf(p.t))
			}
		}
		p.syncs()
		return p.codeNow(given), nil
	}
	stopped, err := p.user(i, what, func(m *Member) error {
		out, err := m.UseSheet(ctxOf(p.t), SheetUse{Look: *look, Code: p.code, Admin: m.ownAdmin(u.Admin), Vaults: u.vaults(), IfNobody: m.ownVault(u), Nobody: !opens})
		if err == nil {
			given = out.Code
		}
		return err
	})
	if err != nil && !stopped {
		return false, err
	}
	return p.codeNow(given), nil
}

// serverSheet uses the sheet on the server, with the computers of drop removed: syncing
// ends then, as its user is told.
func (p *turnsPlay) serverSheet(drop ...string) {
	p.t.Helper()
	look := p.looks(p.box)
	for _, id := range drop {
		look.Drop(id)
	}
	use := SheetUse{Look: *look, Code: p.code}
	if look.Top.Secrets != nil {
		if _, err := p.box.UseSheet(ctxOf(p.t), use); !errors.Is(err, ErrSecretsServer) {
			p.fail("the sheet on a server doesn't say that syncing ends: %v", err)
		}
		use.EndSecrets = true
	}
	var given network.RecoveryCode
	if err := p.step("the sheet on a server", func() error {
		out, err := p.box.UseSheet(ctxOf(p.t), use)
		given = out.Code
		return err
	}); err != nil {
		p.fail("the sheet on a server: %v", err)
	}
	p.codeNow(given)
	if r := roster(p.t, p.box); r.Secrets != nil {
		p.fail("after the sheet on a server syncing goes on")
	}
}

// named reports whether the page shown names those who may open the secrets now,
// beside the computer i itself.
func (p *turnsPlay) named(i int, shown SecretsStand) bool {
	me := p.at(i).Info.Device
	but := func(ids []string) []string {
		out := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == me })
		slices.Sort(out)
		return out
	}
	return slices.Equal(but(shown.Readers), but(p.at(i).SecretsNow().Readers))
}

// playTurns has nobody but honest users: on three computers they turn syncing on
// and off, ask, say yes, replace keys, use the sheet, also on a server, on a computer
// that takes the hub over, and an older kakel's, and lose what a computer keeps of
// their yes. They click on pages that were made before others changed something, and
// computers stop in the middle of it. The play follows by itself what each user said
// yes to, and checks that
//
//   - a computer asks its user about the secrets there are where another than they
//     agreed to started them anew, or what it keeps is gone, or syncing ended there:
//     then always, and otherwise never;
//   - a yes to a page is a yes to those whom the page named, or to nothing;
//   - all that are let in seal with one key, which opens all they ever sealed;
//   - no number is used for two keys;
//   - the sheet ends nobody's access, but where its list says so, and that only
//     where somebody started anew.
func playTurns(t *testing.T, seed int64) (asked, ended, stops int) {
	p := newTurnsPlay(t, seed)
	// run counts the times that somebody started anew, sheetRun is the one that a
	// computer which agreed to nothing can tell was the user's, and yes is the one
	// that each computer's user agreed to last: 0 for none, as ever after it was
	// taken out. Where maybe is set the computer was stopped, and may have kept that,
	// or not.
	run, sheetRun := 0, 1
	var yes [3]int
	var maybe [3]bool
	// back is who may turn it on again after it was the last one to turn it off, -1
	// for nobody.
	back := -1
	used := map[int][]network.NumberedKey{}
	var all []network.NumberedKey
	pages := [3]SecretsStand{p.laptop.SecretsNow(), p.desktop.SecretsNow(), p.third.SecretsNow()}
	readers := func() (out []int) {
		r := roster(t, p.laptop)
		for i := range 3 {
			if p.at(i).readsIn(r) {
				out = append(out, i)
			}
		}
		return out
	}
	// page is what the user of i looks at: now and then it is older than it should
	// be.
	page := func(i int) (shown SecretsStand, old bool) {
		if p.rnd.Intn(3) == 0 {
			return pages[i], true
		}
		return p.at(i).SecretsNow(), false
	}
	// over is what becomes of the yeses as a sheet ends syncing: also of one that asked
	// to be let in, and wasn't yet.
	over := func() { yes, maybe, back = [3]int{}, [3]bool{}, -1 }
	settle := func() {
		t.Helper()
		in := readers()
		for _, i := range in {
			err := p.mends(i)
			if errors.Is(err, ErrSecretsNew) {
				if yes[i] == run && !maybe[i] {
					p.fail("%s is asked about secrets that its user agreed to", p.name(i))
				}
				asked++
				agree := func(m *Member) error { return m.AgreeSecrets(ctxOf(t), p.u(m), m.SecretsNow()) }
				stopped, err := p.user(i, "a yes", agree)
				if stopped {
					err = p.step("a yes again at "+p.name(i), func() error { return agree(p.at(i)) })
				}
				if err != nil {
					p.fail("the yes: %v", err)
				}
			} else if err != nil {
				p.fail("%s makes the key that is due: %v", p.name(i), err)
			} else if alone := len(in) == 1 && yes[i] > 0; yes[i] != run && !maybe[i] && !alone {
				p.fail("%s seals with a key that its user never agreed to, and asks nobody", p.name(i))
			}
			yes[i], maybe[i] = run, false
		}
		var now network.NumberedKey
		for n, i := range in {
			ring, err := p.ringOf(p.at(i))
			if err != nil {
				p.fail("%s can't seal: %v", p.name(i), err)
			}
			if n == 0 {
				now = ring[0]
			} else if ring[0] != now {
				p.fail("%s seals with key %d, and %s with %d", p.name(i), ring[0].Epoch, p.name(in[0]), now.Epoch)
			}
			for _, k := range used[run] {
				if !slices.Contains(ring, k) {
					p.fail("%s can't open the key %d from before", p.name(i), k.Epoch)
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
	for len(p.did) < 40 {
		i := p.rnd.Intn(3)
		in := readers()
		here := slices.Contains(in, i)
		was := roster(t, p.laptop)
		before := [3]SecretsStand{p.laptop.SecretsNow(), p.desktop.SecretsNow(), p.third.SecretsNow()}
		switch p.rnd.Intn(14) {
		case 0, 1, 2:
			if here {
				continue
			}
			shown, old := page(i)
			if len(in) == 0 {
				stopped, err := p.user(i, "on", func(m *Member) error { return m.TurnOnSecrets(ctxOf(t), p.u(m), shown) })
				if errors.Is(err, ErrSecretsLook) && old {
					break
				}
				if err != nil && !stopped {
					p.fail("%v", err)
				}
				if slices.Contains(readers(), i) {
					if back != i {
						run++
					}
					back, yes[i], maybe[i] = -1, run, false
				}
				break
			}
			named := p.named(i, shown)
			stopped, err := p.user(i, "asks", func(m *Member) error { _, err := m.AskSecrets(ctxOf(t), p.u(m), shown); return err })
			switch {
			case errors.Is(err, ErrSecretsLook) && old:
			case stopped:
				maybe[i] = maybe[i] || yes[i] != run
			case err != nil:
				p.fail("%v", err)
			case !named:
				p.fail("the page named %v, and the yes is for others", shown.Readers)
			default:
				yes[i], maybe[i] = run, false
			}
		case 3, 4, 5, 6:
			if len(in) == 0 {
				continue
			}
			by := in[p.rnd.Intn(len(in))]
			for _, a := range p.at(by).SecretsAsks() {
				if stopped, err := p.user(by, "a yes to one", func(m *Member) error { return m.GiveSecrets(ctxOf(t), p.u(m), a.Device, a.Vault) }); err != nil && !stopped {
					p.fail("%v", err)
				}
			}
		case 7, 8:
			if !here {
				continue
			}
			stopped, err := p.user(i, "off", func(m *Member) error { return m.TurnOffSecrets(ctxOf(t), p.u(m)) })
			if err != nil && !stopped {
				p.fail("%v", err)
			}
			if slices.Contains(readers(), i) {
				// Nothing changed, but its yes may be taken back.
				maybe[i] = true
				break
			}
			if yes[i], maybe[i] = 0, false; len(in) == 1 {
				back = i
			}
		case 9:
			if p.rnd.Intn(2) == 0 {
				p.did = append(p.did, p.name(i)+" forgets what it agreed to")
				p.must(forget(p.at(i)))
				yes[i], maybe[i] = 0, false
				break
			}
			if i == p.hub {
				continue
			}
			m, admin, vault := p.at(i), adminKey(t), newVault(t)
			if err := p.step("new keys for "+p.name(i), func() error {
				// One that a busy hub didn't answer is settled first, as the app does.
				_, _ = m.MendKeys(ctxOf(t))
				if d, _ := roster(t, m).Device(m.Info.Device); slices.Equal(d.Admin, pubOfKey(admin)) {
					return nil
				}
				_, err := m.ReplaceKeysWith(ctxOf(t), KeyReplacement{Unlocked: p.u(m), Admin: admin, AdminItem: "a", Vault: vault, VaultItem: "v"})
				return err
			}); err != nil {
				p.fail("%v", err)
			}
			*[]*ed25519.PrivateKey{&p.admin, &p.admin2, &p.admin3}[i] = admin
			p.has[m] = append([]*ecdh.PrivateKey{vault}, p.has[m]...)
			if back == i {
				back = -1
			}
		case 10:
			carries := p.rnd.Intn(3) > 0
			_ = p.step(fmt.Sprintf("an older kakel's sheet, which carries the secrets on: %v", carries), func() error { p.oldSheet(carries); return nil })
			if !carries && was.Secrets != nil {
				over()
			}
		case 11:
			if p.rnd.Intn(3) > 0 {
				continue
			}
			if p.serverSheet(); was.Secrets != nil {
				over()
			}
		case 12, 13:
			look := p.looks(p.at(i))
			opens, takes := p.rnd.Intn(2) == 0, p.hub < 0 && p.rnd.Intn(3) == 0
			counts, err := p.sheet(i, "", look, opens, takes)
			if err != nil {
				p.fail("the sheet: %v", err)
			}
			if !counts || was.Secrets == nil {
				break
			}
			after, kept := readers(), 0
			for x := range 3 {
				w, still := look.Row(p.at(x).Info.Device), slices.Contains(after, x)
				if w.Secrets && w.SecretsEnd || slices.Contains(in, x) && !w.Secrets && !w.SecretsEnd {
					p.fail("the list says of %s that it may open the secrets %v, and loses them %v", p.name(x), w.Secrets, w.SecretsEnd)
				}
				if w.SecretsCome && x != i {
					p.fail("the list lets %s in, and it is used on %s", p.name(x), p.name(i))
				}
				if w.Secrets && !w.SecretsCome {
					kept++
				} else if slices.Contains(in, x) {
					ended++
				}
				if w.SecretsEnd {
					if run == sheetRun || yes[i] == run && !maybe[i] {
						p.fail("the sheet ends the access of %s, though its user let it in", p.name(x))
					}
					yes[x], maybe[x] = 0, false
				}
				if still != w.Secrets && (opens || !w.SecretsCome) {
					p.fail("the list says that %s may open the secrets %v, and after it that is %v", p.name(x), w.Secrets, still)
				}
			}
			if len(after) == 0 {
				break
			}
			if kept == 0 {
				run++
			}
			sheetRun = run
			for x := range yes {
				if yes[x] > 0 || x == i && slices.Contains(after, i) {
					yes[x] = run
				}
			}
		}
		pages = before
		settle()
	}
	t.Logf("%d questions, %d ended, %d stops: %s", asked, ended, p.stops, strings.Join(p.did, "\n       "))
	return asked, ended, p.stops
}

const (
	turnsSeedEnv = "KAKEL_TURNS_SEED"
	turnsRunsEnv = "KAKEL_TURNS_RUNS"
)

// eachTurns runs play with some seeds, or as the environment says.
func eachTurns(t *testing.T, play func(t *testing.T, seed int64)) {
	seed, runs := time.Now().UnixNano(), 24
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
	var asked, ended, stops atomic.Int64
	eachTurns(t, func(t *testing.T, seed int64) {
		a, e, s := playTurns(t, seed)
		asked.Add(int64(a))
		ended.Add(int64(e))
		stops.Add(int64(s))
	})
	t.Logf("%d questions, the sheet ended the access of %d, and a computer stopped %d times", asked.Load(), ended.Load(), stops.Load())
}

// stolenPlay is what playStolen goes by.
type stolenPlay struct {
	*turnsPlay
	thief *Member
	th    *secretsThief
	// said says of the laptop and the desktop that its user said yes to the secrets
	// since they last turned them off there, or were told that it loses them.
	said [2]bool
	// over are the versions with which a sheet ended that, for one that hasn't heard
	// of it yet, as the thief had taken it out.
	over [2]uint64
	// pages are what the two showed before the thief's last turn.
	pages [2]SecretsStand
	// ours are the keys that the two sealed with.
	ours []network.NumberedKey
}

func (p *stolenPlay) theirs(id string) bool { return id == p.th.id(0) || id == p.th.id(1) }

// in reports whether m is in the network.
func (p *stolenPlay) in(m *Member) bool {
	p.t.Helper()
	_, in := roster(p.t, p.box).Device(m.Info.Device)
	return in
}

// its reports whether the computer i is in the network with the keys it has.
func (p *stolenPlay) its(i int) bool {
	p.t.Helper()
	m := p.at(i)
	d, is := roster(p.t, p.box).Device(m.Info.Device)
	return is && slices.Equal(d.Admin, pubOfKey(p.u(m).Admin)) && slices.Equal(d.DeviceKey, pubOfKey(m.Keys.Device)) && slices.Equal(d.BoxKey, m.Keys.Box.PublicKey().Bytes())
}

// check is what must hold at any time.
func (p *stolenPlay) check() {
	p.t.Helper()
	for i := range p.said {
		if p.over[i] > 0 && roster(p.t, p.at(i)).Version >= p.over[i] {
			p.said[i], p.over[i] = false, 0
		}
		ring, err := p.ringOf(p.at(i))
		if err != nil {
			continue
		}
		if slices.Contains(p.th.made, ring[0]) || slices.Contains(p.th.old, ring[0]) {
			p.fail("%s seals with the key %d, which the thief has", p.name(i), ring[0].Epoch)
		}
		if !p.said[i] {
			p.fail("%s seals, and its user never said yes to it, or took that back", p.name(i))
		}
		if !slices.Contains(p.ours, ring[0]) {
			p.ours = append(p.ours, ring[0])
		}
	}
	for _, m := range append(p.all(), p.box) {
		_, rs, err := m.chain()
		p.must(err)
		for _, k := range network.SecretsKeysOf(rs, p.th.vaults...) {
			if slices.Contains(p.ours, k) {
				p.fail("the thief opens the key %d that others seal with", k.Epoch)
			}
		}
	}
}

// does has the user of i do one thing, and reports whether it was done, or may have
// been.
func (p *stolenPlay) does(i int, what string, do func(m *Member) error) bool {
	p.t.Helper()
	trouble, err := p.user(i, what, do)
	return trouble || err == nil || MayStand(err)
}

// goes is one thing that the user does at the computer i. They go by the page that
// it showed, which may be from before the thief's turn.
func (p *stolenPlay) goes(i int) {
	p.t.Helper()
	defer p.check()
	asks := errors.Is(p.mends(i), ErrSecretsNew)
	if !p.in(p.at(i)) {
		return
	}
	p.check()
	m, shown := p.at(i), p.at(i).SecretsNow()
	if !p.calm && p.rnd.Intn(2) == 0 {
		shown = p.pages[i]
	}
	u, some := p.u(m), p.calm || p.rnd.Intn(2) == 0
	switch {
	case slices.ContainsFunc(shown.Readers, p.theirs):
		// They look at who may open them, and say yes to nothing.
	case asks:
		if p.does(i, "a yes", func(m *Member) error { return m.AgreeSecrets(ctxOf(p.t), u, shown) }) {
			p.said[i] = true
		}
	case !shown.On:
		if some && p.does(i, "on", func(m *Member) error { return m.TurnOnSecrets(ctxOf(p.t), u, shown) }) {
			p.said[i] = true
		}
	case !shown.Here:
		if m.Told().SecretsAsk != nil {
			if !p.calm && p.rnd.Intn(4) == 0 && p.step("no more asking at "+p.name(i), func() error { return m.StopAsking(ctxOf(p.t)) }) == nil {
				p.said[i] = p.at(i).SecretsNow().Here && p.said[i]
			}
		} else if some && p.does(i, "asks", func(m *Member) error { _, err := m.AskSecrets(ctxOf(p.t), u, shown); return err }) {
			p.said[i] = true
		}
	case !p.calm && p.rnd.Intn(5) == 0:
		// An off that stopped before its first step is lost, as all that a computer
		// never kept is: the yes stays as it was, and no computer heard of it. The
		// user sees the page as it was when it is started again, and kakel goes by
		// the yes it has. Taking it back is the first thing that an off keeps, before
		// a version is sent anywhere (changeSecrets), so where the yes is still all
		// there, the off did nothing. Here that is an off clicked on an old page,
		// where the computer was let in no more, that stopped at its first step.
		was, err := m.secretsYeses()
		p.must(err)
		if p.does(i, "off", func(m *Member) error { return m.TurnOffSecrets(ctxOf(p.t), u) }) && !p.at(i).readsIn(roster(p.t, p.box)) && !p.kept(i, was) {
			p.said[i] = false
		}
	case !p.calm && p.rnd.Intn(8) == 0:
		p.offLater(i)
	default:
		for _, a := range m.SecretsAsks() {
			if !p.theirs(a.Device) {
				p.does(i, "a yes to one", func(m *Member) error { return m.GiveSecrets(ctxOf(p.t), u, a.Device, a.Vault) })
			}
		}
	}
}

// kept reports whether the computer i still keeps the yeses was, which it had before
// its user did something, and has some.
func (p *stolenPlay) kept(i int, was secretsYeses) bool {
	p.t.Helper()
	now, err := p.at(i).secretsYeses()
	p.must(err)
	return len(was) > 0 && slices.EqualFunc(was, now, func(a, b secretsYes) bool { return a.Version == b.Version && bytes.Equal(a.Roster, b.Roster) })
}

// offLater has the user of i turn syncing off, as the thief has the hub: it answers
// nothing, and hands the version out later.
func (p *stolenPlay) offLater(i int) {
	p.t.Helper()
	m := p.at(i)
	cur := roster(p.t, m)
	if !p.its(i) || !m.readsIn(cur) {
		return
	}
	next := cur.Next()
	next.DropSecretsReaders(m.Info.Device)
	sr, _, err := network.Sign(next, p.u(m).Admin)
	if err != nil {
		return
	}
	_, err = m.disagree()
	p.must(err)
	p.said[i] = false
	p.did = append(p.did, "off at "+p.name(i)+", and the hub keeps it to itself")
	p.check()
	if p.rnd.Intn(3) == 0 {
		return
	}
	c := p.thief.clientAs(cur.Relays[0], p.thief.Keys.Device)
	defer c.Close()
	_ = p.step("the hub hands that out", func() error {
		_, err := c.PushRosters(ctxOf(p.t), relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{sr}})
		return err
	})
}

// uses is sheet, as a user does it who unticks any in the list that isn't theirs and
// that it says may open the secrets, or with all, any that isn't theirs.
func (p *stolenPlay) uses(i int, all, takes bool) bool {
	p.t.Helper()
	if !p.knows(i) {
		return false
	}
	look, opens := p.looks(p.at(i)), p.calm || p.rnd.Intn(4) > 0
	for j := range look.Rows {
		w := &look.Rows[j]
		if p.theirs(w.ID) && (all || w.Secrets) {
			look.Drop(w.ID)
		}
		if w.ID == p.laptop.Info.Device || w.ID == p.desktop.Info.Device {
			w.Keep = w.Keep || !w.Invite
		}
	}
	look.Ticked()
	counts, err := p.sheet(i, fmt.Sprintf(" with the thief removed: %v", all), look, opens, takes)
	if err != nil || !counts {
		return false
	}
	for j := range p.said {
		w, reads := look.Row(p.at(j).Info.Device), p.at(j).readsIn(roster(p.t, p.box))
		if w != nil && w.SecretsEnd {
			p.over[j] = roster(p.t, p.box).Version
		} else if j == i && reads && w != nil && w.Secrets {
			p.said[j] = true
		}
	}
	p.check()
	return true
}

// knows reports whether the computer i knows the recovery code there is. One that the
// thief took out doesn't hear of a new sheet, and refuses it.
func (p *stolenPlay) knows(i int) bool {
	p.t.Helper()
	return slices.Equal(roster(p.t, p.at(i)).RecoveryKey, pubOfKey(p.code.AdminKey()))
}

// ended is syncing ended by a sheet, of a server or of an older kakel.
func (p *stolenPlay) ended() {
	p.t.Helper()
	was := roster(p.t, p.box).Secrets != nil
	if p.rnd.Intn(2) == 0 {
		p.serverSheet()
	} else {
		p.must(p.step("a sheet of beta.32", func() error { p.sheetAfter(roster(p.t, p.box), false); return nil }))
	}
	if now := roster(p.t, p.box).Version; was {
		p.over = [2]uint64{now, now}
	}
	p.check()
}

// lost has the user of i turn syncing on in a version that never stands: the thief
// has the hub and says no to it, or the sheet was used on another side meanwhile. The
// thief has seen it, and starts anew with a key of the same name, let in alone, and
// then lets that computer in with its line from there.
func (p *stolenPlay) lost(i int) {
	p.t.Helper()
	r := roster(p.t, p.box)
	if !p.its(i) || !p.in(p.thief) || !r.IsAdminKey(pubOfKey(p.admin3)) {
		return
	}
	if len(r.SecretsReaders()) > 0 {
		if p.hub >= 0 && p.at(p.hub).readsIn(r) {
			// The hub doesn't take that it is taken off itself.
			return
		}
		// The thief turns all of it off first.
		var off []network.Device
		p.thiefPush(p.thief, func(r *network.Roster) ed25519.PrivateKey {
			for _, rd := range r.SecretsReaders() {
				if d, is := r.Device(rd.Device); is && !p.theirs(d.ID) {
					off = append(off, d)
					r.Drop(d.ID)
					dropAdmin(r, d.Admin)
				}
			}
			r.DropSecretsReaders()
			return p.admin3
		}, func(r *network.Roster) ed25519.PrivateKey {
			for _, d := range off {
				if r.Devices = append(r.Devices, d); !r.IsAdminKey(d.Admin) {
					r.Admins = append(r.Admins, d.Admin)
				}
			}
			return p.admin3
		})
		p.did = append(p.did, "the thief has nobody let in")
		p.syncs()
		p.check()
	}
	m, cur := p.at(i), roster(p.t, p.box)
	if len(cur.SecretsReaders()) > 0 || !p.its(i) || roster(p.t, m).Version != cur.Version {
		return
	}
	var lost *network.Roster
	if p.rnd.Intn(2) == 0 {
		next := cur.Next()
		vk, err := m.VaultKeyOf(p.u(m))
		p.must(err)
		var before network.SecretsRing
		if _, rs, err := m.chain(); err == nil {
			before = network.SecretsKeysOf(rs, p.has[m]...)
		}
		_, err = network.NewSecrets(&next, []network.SecretsReader{{Device: m.Info.Device, Vault: vk}}, before, 0)
		p.must(err)
		if _, lost, err = network.Sign(next, p.u(m).Admin); err != nil {
			return
		}
		p.must(m.agree(lost))
		p.did = append(p.did, "on at "+p.name(i)+", and the hub says no")
	} else {
		if err := paced(func() error { return m.TurnOnSecrets(ctxOf(p.t), p.u(m), m.SecretsNow()) }); err != nil {
			return
		}
		lost = roster(p.t, m)
		p.did = append(p.did, "on at "+p.name(i)+", and the sheet on another side")
		p.sheetAfter(cur, true)
		p.syncs()
	}
	p.th.saw(lost)
	p.check()
	if p.rnd.Intn(4) == 0 {
		// Something else comes of it.
		return
	}
	line, in := lost.Secrets.Reader(m.Info.Device)
	if !in {
		return
	}
	took := p.thiefPush(p.thief, func(r *network.Roster) ed25519.PrivateKey {
		r.Secrets = &network.Secrets{Epoch: lost.Secrets.Epoch, KeyCheck: lost.Secrets.KeyCheck,
			Readers:  []network.SecretsReader{{Device: p.th.id(0), Vault: p.th.vault(0, pubOfKey(p.admin3)), Box: []byte("junk")}},
			Recovery: []byte("junk"), RecoveryFor: r.RecoveryBoxKey}
		return p.admin3
	}, func(r *network.Roster) ed25519.PrivateKey {
		r.Secrets.Readers, r.Secrets.Due = append(r.Secrets.Readers, line), true
		return p.admin3
	})
	p.did = append(p.did, fmt.Sprintf("the thief starts anew with the name of that key: %d versions", took))
	p.syncs()
	p.check()
	p.goes(i)
}

// anew are versions of the thief's after cur: all that are let in go, and come back
// with a key of the thief's that has the old ones in it.
func (p *stolenPlay) anew(add func(what string, key ed25519.PrivateKey, edit func(r *network.Roster)) bool) {
	th, rnd := p.th, p.rnd
	var off []network.SecretsReader
	var lines []network.Device
	add("all that are let in off", p.admin3, func(r *network.Roster) {
		for _, rd := range r.SecretsReaders() {
			if d, is := r.Device(rd.Device); is && !p.theirs(d.ID) {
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
	if len(lines) == 0 {
		// Nobody was let in, and those who were before are let in again.
		for _, d := range th.honest {
			if i := slices.IndexFunc(th.lines, func(l network.SecretsReader) bool { return l.Device == d.ID }); i >= 0 {
				add("one let in with its key from before", p.admin3, func(r *network.Roster) { _ = network.LetInSecrets(r, key, d.ID, th.lines[i].Vault) })
			}
		}
	}
	if rnd.Intn(2) == 0 {
		add("one more key", p.admin3, makes(func(r *network.Roster) []network.SecretsReader { return r.SecretsReaders() }))
	}
	if rnd.Intn(3) == 0 {
		add("the thief off the secrets", p.admin3, func(r *network.Roster) { r.DropSecretsReaders(th.id(0)) })
	}
}

// steals is the thief's turn.
func (p *stolenPlay) steals() {
	p.t.Helper()
	if !p.in(p.thief) {
		return
	}
	cur := roster(p.t, p.thief)
	var run []network.SignedRoster
	var said []string
	at := cur
	if p.rnd.Intn(2) == 0 {
		p.anew(func(what string, key ed25519.PrivateKey, edit func(r *network.Roster)) bool {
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
		})
	}
	for range p.rnd.Intn(4) {
		if sr, now, what, ok := p.th.next(at); ok {
			run, said, at = append(run, sr), append(said, what), now
			p.th.saw(now)
		}
	}
	if len(run) > 0 {
		c := p.thief.clientAs(cur.Relays[0], p.thief.Keys.Device)
		err := paced(func() error {
			_, err := c.PushRosters(ctxOf(p.t), relay.RosterPush{Base: cur.Version, Rosters: run})
			return err
		})
		c.Close()
		p.did = append(p.did, said...)
		if err != nil {
			p.did = append(p.did, fmt.Sprintf("(the hub says %v)", err))
		}
	}
	p.syncs()
	p.check()
}

// playStolen has a third computer that was let in, and had its store open. Then its
// user turned syncing off there, or the sheet ended it for all, and it was stolen. The
// thief has its admin key, its vault key and all the keys up to then, and a laptop of
// their own in the network with another admin key. They sign what the rules take, at
// random, and now and then start anew with the old keys sealed in theirs. The user goes
// on meanwhile, as in playTurns, and doesn't know of the thief, but says yes only where
// the page they look at names computers of their own, and unticks in the sheet's list
// any other that it says may open the secrets.
//
// Never does an honest computer seal with a key that the thief made or opens, and
// never one whose user didn't say yes to it, or took that back. At the end the thief
// is removed, with the admin key alone or with the sheet, and the user gets both
// computers going again, with nothing lost.
func playStolen(t *testing.T, seed int64) (sealed, stops int) {
	p := &stolenPlay{turnsPlay: newTurnsPlay(t, seed), said: [2]bool{true, false}}
	rnd, thief := p.rnd, p.third
	p.thief, p.often = thief, 2
	if p.said[1] = rnd.Intn(2) == 0; p.said[1] {
		p.on(p.desktop, p.third)
	} else {
		p.on(p.third)
	}
	p.did = append(p.did, fmt.Sprintf("on, and the desktop let in: %v", p.said[1]))
	// The server too, or a sheet used there is on another side.
	p.syncs()
	first := p.seals(p.laptop)
	_, rs, err := thief.chain()
	p.must(err)
	ends := rnd.Intn(3) == 0
	if !ends {
		p.must(p.step("off at the third", func() error { return thief.TurnOffSecrets(ctxOf(t), p.u(thief)) }))
		if rnd.Intn(3) == 0 {
			p.must(p.mends(0))
		}
	}
	own, err := NewKeys()
	p.must(err)
	th := &secretsThief{h: p.secretsHome, rnd: rnd, keys: []ed25519.PrivateKey{p.admin3, adminKey(t)}, devices: []Keys{thief.Keys, own},
		vaults: []*ecdh.PrivateKey{p.has[thief][0], newVault(t)}}
	p.th = th
	for i := range 2 {
		d, _ := roster(t, thief).Device(p.at(i).Info.Device)
		th.honest = append(th.honest, d)
	}
	for _, r := range rs {
		th.saw(r)
	}
	th.old = network.SecretsKeysOf(rs, th.vaults...)
	if !slices.Contains(th.old, first) {
		t.Fatal("the thief doesn't have the key from before")
	}
	if ends {
		p.ended()
	}
	p.thiefPush(thief, func(r *network.Roster) ed25519.PrivateKey {
		d := own.Line(network.RoleAdmin)
		d.Admin = pubOfKey(th.keys[1])
		r.Devices, r.Admins = append(r.Devices, d), append(r.Admins, d.Admin)
		return p.admin3
	})
	p.syncs()
	p.check()
	for turn := range 5 {
		if turn == 0 || rnd.Intn(3) > 0 {
			p.pages = [2]SecretsStand{p.laptop.SecretsNow(), p.desktop.SecretsNow()}
		}
		if rnd.Intn(4) == 0 {
			p.lost(rnd.Intn(2))
		} else {
			p.steals()
		}
		for range 1 + rnd.Intn(3) {
			p.goes(rnd.Intn(2))
		}
		switch rnd.Intn(8) {
		case 0, 1:
			i := rnd.Intn(2)
			p.uses(i, false, p.hub < 0 && rnd.Intn(3) == 0 && p.its(0) && p.its(1))
		case 2:
			p.ended()
		}
	}

	// The thief is removed: with the admin key, where that is enough, and else with
	// the sheet.
	p.calm = true
	byKey := rnd.Intn(2) == 0 && p.its(0) && p.its(1)
	for i := range 2 {
		if _, is := roster(t, p.laptop).Device(th.id(i)); byKey && is {
			byKey = p.step("the thief removed with the admin key", func() error {
				u := p.u(p.laptop)
				_, err := p.laptop.Remove(ctxOf(t), RemoveRequest{Device: th.id(i), Admin: u.Admin, Vault: u.Vault})
				return err
			}) == nil
		}
	}
	if !byKey && !p.uses(0, true, false) && !p.uses(1, true, false) {
		if p.knows(0) || p.knows(1) {
			p.fail("the sheet doesn't win")
		}
		p.serverSheet(th.id(0), th.id(1))
		now := roster(t, p.box).Version
		p.over = [2]uint64{now, now}
	}
	p.check()
	var left []int
	for i := range 2 {
		// One with other keys in its line needs a new invite, as its row said.
		if p.its(i) {
			left = append(left, i)
		}
	}
	for range 8 {
		for _, i := range left {
			p.goes(i)
		}
	}
	t.Logf("%d keys sealed with, %d made by the thief, %d stops: %s", len(p.ours), len(th.made), p.stops, strings.Join(p.did, "\n       "))
	var now network.NumberedKey
	for n, i := range left {
		ring, err := p.ringOf(p.at(i))
		if err != nil {
			p.fail("with the thief gone %s can't seal: %v (%+v)", p.name(i), err, p.at(i).SecretsNow())
		}
		if n > 0 && ring[0] != now {
			p.fail("with the thief gone the two seal with two keys")
		}
		if now = ring[0]; i == 0 && !slices.Contains(ring, first) {
			p.fail("the laptop lost what was sealed at first")
		}
	}
	return len(p.ours), p.stops
}

func TestWhateverAThiefWhoHadTheSecretsDoes(t *testing.T) {
	var sealed, stops atomic.Int64
	eachTurns(t, func(t *testing.T, seed int64) {
		n, s := playStolen(t, seed)
		sealed.Add(int64(n))
		stops.Add(int64(s))
	})
	t.Logf("%d keys were sealed with, and a computer stopped %d times", sealed.Load(), stops.Load())
}
