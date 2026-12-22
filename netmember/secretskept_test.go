package netmember

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	mrand "math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// anywhere reports whether value is in m's vault file or Recently deleted.
func (p *secretsPlay) anywhere(m *Member, value string) bool {
	p.t.Helper()
	return p.hasValue(m, value) || slices.Contains(removedValues(p.t, p, m), value)
}

// leakedTo names those of ms that have value, in the vault file or Recently
// deleted.
func (p *secretsPlay) leakedTo(value string, ms ...*Member) []string {
	p.t.Helper()
	var out []string
	for _, m := range ms {
		if p.anywhere(m, value) {
			out = append(out, m.Info.DeviceName)
		}
	}
	return out
}

// writtenAnew has another program write m's vault file anew: new IDs, no
// marks, no Keep on this computer only, in the order order puts them.
func (p *secretsPlay) writtenAnew(m *Member, order func([]secrets.Export)) {
	p.t.Helper()
	p.must(p.vault(m).StopSyncing(roster(p.t, m).Network, m.Info.Device))
	all, err := p.vault(m).Everything()
	p.must(err)
	for _, it := range all {
		p.must(p.vault(m).Remove(it.ID))
	}
	order(all)
	for _, it := range all {
		_, err := p.vault(m).Put(secrets.Item{Name: it.Name, Kind: it.Kind, User: it.User}, it.Value)
		p.must(err)
	}
}

// Row 29: an item kept here, with the others keeping their copy, is changed
// here. Another item comes with its name and the value it had before Keep here
// (a copy the user made, or the others' copy back), and another program writes
// the file anew, again and again. The item with the value now is the one kept
// here, never the one with the value before: the value kept here never goes,
// and no item piles up.
func TestAnItemWithTheKeptOnesEarlierValueDoesntTakeItsPlace(t *testing.T) {
	for _, oldFirst := range []bool{true, false} {
		t.Run(fmt.Sprint("the earlier value first ", oldFirst), func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			gh := p.put(p.laptop, "GitHub", "old-open")
			p.round()
			_, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
			p.must(err)
			p.change(p.laptop, "GitHub", "kept-now")
			p.round()
			p.put(p.laptop, "GitHub", "old-open")
			p.round()
			laptop, desktop := p.has(p.laptop), p.has(p.desktop)
			for range 4 {
				p.writtenAnew(p.laptop, func(all []secrets.Export) {
					slices.SortFunc(all, func(a, b secrets.Export) int {
						if oldFirst {
							return strings.Compare(a.Value, b.Value)
						}
						return strings.Compare(b.Value, a.Value)
					})
				})
				p.round()
				p.round()
				if l := p.leakedTo("kept-now", p.desktop, p.third); len(l) > 0 {
					t.Fatalf("the value kept here is on %q", l)
				}
				if kept := p.keptValues(p.laptop); !slices.Equal(kept, []string{"kept-now"}) {
					t.Errorf("the values of the items kept here are %q", kept)
				}
				if got := p.has(p.laptop); !slices.Equal(got, laptop) {
					t.Errorf("the laptop has %q, and had %q", got, laptop)
				}
				if got := p.has(p.desktop); !slices.Equal(got, desktop) {
					t.Errorf("the desktop has %q, and had %q", got, desktop)
				}
			}
		})
	}
}

// keptValues are the values of the items of m's vault file kept here.
func (p *secretsPlay) keptValues(m *Member) []string {
	p.t.Helper()
	all, err := p.vault(m).Everything()
	p.must(err)
	var out []string
	for _, it := range all {
		if it.KeepHere {
			out = append(out, it.Value)
		}
	}
	slices.Sort(out)
	return out
}

// Remove on an item kept here, where the others keep their copy as their own,
// takes it from this computer alone: the others keep theirs, also where they
// changed it since, and the value kept here never goes. Their copy isn't put
// back here as another item either.
func TestRemovingAKeptItemLeavesTheOthersTheirs(t *testing.T) {
	for _, c := range []struct {
		name               string
		changed, theyAfter bool
	}{{"as it was", false, false}, {"changed here", true, false}, {"changed here and there", true, true}} {
		t.Run(c.name, func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			gh := p.put(p.laptop, "GitHub", "theirs-one")
			p.round()
			_, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
			p.must(err)
			if c.changed {
				p.change(p.laptop, "GitHub", "mine-only")
			}
			p.round()
			theirs := "theirs-one"
			if c.theyAfter {
				theirs = "theirs-two"
				p.change(p.desktop, "GitHub", theirs)
				p.round()
			}
			_, err = p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), gh.ID)
			p.must(err)
			p.round()
			p.round()
			for _, m := range []*Member{p.desktop, p.third} {
				if !p.hasValue(m, theirs) {
					t.Errorf("%s lost its own copy GitHub=%s: has %q, deleted %q", m.Info.DeviceName, theirs, p.has(m), removedValues(t, p, m))
				}
			}
			p.nowhereBut("mine-only", p.desktop, p.third)
			if got := p.has(p.laptop); len(got) != 0 {
				t.Errorf("the laptop has %q after Remove", got)
			}
		})
	}
}

// joinAdminAt is joinAdmin, with the network kept under root.
func joinAdminAt(t *testing.T, laptop *Member, admin ed25519.PrivateKey, root, name string) (*Member, ed25519.PrivateKey) {
	t.Helper()
	ctx := ctxOf(t)
	inv, err := laptop.Invite(ctx, network.RoleAdmin, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	own := adminKey(t)
	k, err := Join(ctx, root, JoinRequest{Link: inv.Link, DeviceName: name, Admin: own.Public().(ed25519.PublicKey), AdminItem: "item-" + name}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	e, ok, err := laptop.Enrolment(ctx, inv.Invite.ID(), time.Now())
	if err != nil || !ok {
		t.Fatalf("no enrolment: %v, %v", ok, err)
	}
	if err := laptop.Approve(ctx, e, admin); err != nil {
		t.Fatal(err)
	}
	if ok, err := k.Approved(ctx); !ok || err != nil {
		t.Fatalf("not approved: %v, %v", ok, err)
	}
	return k, own
}

// The third computer keeps an item here, is removed from the network, leaves
// it, and is let in again, with the same vault file. The item stays here, also
// where an older kakel saves the file, without its marks and its flag, before
// or after the first settling: what this computer noted outlives the network's
// folder.
func TestAKeptItemStaysHereAfterLeavingAndJoiningAgain(t *testing.T) {
	for _, how := range []string{"no older save", "an older save before the first settling", "an older save after it"} {
		t.Run(how, func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			gh := p.put(p.third, "GitHub", "one")
			p.round()
			_, err := p.third.KeepSecretHere(p.u(p.third), p.vault(p.third), gh.ID, true)
			p.must(err)
			p.change(p.third, "GitHub", "kept-on-third")
			p.round()
			u := p.u(p.desktop)
			p.must(paced(func() error {
				_, err := p.desktop.Remove(ctxOf(t), RemoveRequest{Device: p.third.Info.Device, Admin: u.Admin, Vault: u.Vault})
				return err
			}))
			p.syncPaced(p.laptop)
			p.syncPaced(p.desktop)
			_ = paced(func() error { _, err := p.laptop.MendSecrets(ctxOf(t), p.u(p.laptop)); return err })
			old := p.third
			root := filepath.Dir(filepath.Dir(old.Dir))
			if filepath.Dir(old.Dir) != Base(root) {
				t.Fatalf("the network's folder %s isn't under a root", old.Dir)
			}
			p.must(old.Leave())
			n3, a3 := joinAdminAt(t, p.laptop, p.admin, root, "third")
			n3.SetHubAt(p.oldAddr(), p.old.at)
			p.secretsHome.has[n3] = p.secretsHome.has[old]
			p.files[n3] = p.files[old]
			p.third, p.admin3 = n3, a3
			p.sync()
			p.letIn(p.laptop, n3)
			if how == "an older save after it" {
				p.settle(n3)
			}
			if how != "no older save" {
				p.olderSave(n3)
			}
			p.round()
			p.round()
			if l := p.leakedTo("kept-on-third", p.laptop, p.desktop); len(l) > 0 {
				t.Errorf("the value kept on the third is on %q", l)
			}
			if !p.keptHere(p.third, "GitHub") {
				t.Errorf("the item isn't kept here: %q", p.has(p.third))
			}
		})
	}
}

// No value typed in an item kept on this computer only may ever be on another:
// the laptop edits, renames, keeps, lets go and removes items, puts backups back
// in any order, has an older kakel save the file and another program write it
// anew, makes two items with one value or one name, and the desktop edits, at
// random. In odd seeds the third shares the laptop's vault file, as a roaming
// profile does, and takes its turn in each round: what it keeps here is the
// laptop's too, and no item piles up. Set KAKEL_KEPT_SEEDS for more seeds
// ("0-999", or seeds by spaces), each of 40 steps, and KAKEL_KEPT_SHOW to see
// each step.
func TestNoValueKeptHereGoesToAnotherComputer(t *testing.T) {
	seeds, steps := []int64{0, 1}, 15
	if s := os.Getenv("KAKEL_KEPT_SEEDS"); s != "" {
		seeds, steps = nil, 40
		for _, f := range strings.Fields(s) {
			var a, b int64
			if _, err := fmt.Sscanf(f, "%d-%d", &a, &b); err == nil {
				for n := a; n <= b; n++ {
					seeds = append(seeds, n)
				}
				continue
			}
			if _, err := fmt.Sscan(f, &a); err != nil {
				t.Fatalf("KAKEL_KEPT_SEEDS: %v", err)
			}
			seeds = append(seeds, a)
		}
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) { playKept(t, seed, steps) })
	}
}

// playKept is one seed of TestNoValueKeptHereGoesToAnotherComputer.
func playKept(t *testing.T, seed int64, steps int) {
	rnd := mrand.New(mrand.NewSource(seed))
	p := newSecretsPlay(t)
	p.letInAll()
	lap := p.laptop
	shared := seed%2 == 1
	if shared {
		shareFile(p, lap, p.third)
	}
	// forbid are values typed into an item while kept here; open are values
	// typed into an item that isn't (or was let go), which may go anywhere.
	forbid, open := map[string]bool{}, map[string]bool{}
	// keptVals are, by item ID, the values typed in it while kept here.
	keptVals := map[string][]string{}
	var backups [][]byte
	n := 0
	fresh := func() string { n++; return fmt.Sprintf("v%d-%d-%x", seed, n, rnd.Uint32()) }
	names := []string{"GitHub", "Mail", "Bank"}
	var log []string
	say := func(f string, a ...any) { log = append(log, fmt.Sprintf(f, a...)) }
	for i := range 4 {
		v := fresh()
		p.put(lap, names[i%3]+fmt.Sprint(i), v)
		open[v] = true
	}
	p.round()
	check := func(step int) {
		for _, m := range []*Member{p.desktop, p.third} {
			vals := removedValues(t, p, m)
			if !shared || m != p.third {
				// The third's file, shared, is the laptop's.
				all, err := p.vault(m).Everything()
				p.must(err)
				for _, e := range all {
					vals = append(vals, e.Value)
				}
			}
			for _, v := range vals {
				if forbid[v] && !open[v] {
					t.Fatalf("seed %d step %d: %s, kept here, is on %s\n%s", seed, step, v, m.Info.DeviceName, strings.Join(log, "\n"))
				}
			}
		}
	}
	for step := range steps {
		all, _ := p.vault(lap).Everything()
		pick := func() (secrets.Export, bool) {
			if len(all) == 0 {
				return secrets.Export{}, false
			}
			return all[rnd.Intn(len(all))], true
		}
		switch r := rnd.Intn(20); {
		case r < 2:
			// A new item, now and then with a kept value or name.
			v, name := fresh(), names[rnd.Intn(3)]+fmt.Sprint(rnd.Intn(3))
			if it, ok := pick(); ok && rnd.Intn(2) == 0 {
				name = it.Name
			}
			if it, ok := pick(); ok && rnd.Intn(3) == 0 {
				v = it.Value
			}
			_, err := p.vault(lap).Put(secrets.Item{Name: name, Kind: secrets.Password, User: "robin"}, v)
			p.must(err)
			open[v] = true
			say("step %d: new %s=%s", step, name, v)
		case r < 6:
			if it, ok := pick(); ok {
				v := fresh()
				_, err := p.vault(lap).Put(it.Item, v)
				p.must(err)
				if it.KeepHere {
					forbid[v] = true
					keptVals[it.ID] = append(keptVals[it.ID], v)
				} else {
					open[v] = true
				}
				say("step %d: edit %s %s kept=%v -> %s", step, it.ID[:6], it.Name, it.KeepHere, v)
			}
		case r < 7:
			if it, ok := pick(); ok {
				it.Item.Name = names[rnd.Intn(3)] + fmt.Sprint(rnd.Intn(3))
				_, err := p.vault(lap).Put(it.Item, it.Value)
				p.must(err)
				say("step %d: rename %s -> %s", step, it.ID[:6], it.Item.Name)
			}
		case r < 9:
			if it, ok := pick(); ok {
				others := rnd.Intn(2) == 0
				_, err := lap.KeepSecretHere(p.u(lap), p.vault(lap), it.ID, others)
				say("step %d: keep %s %s others=%v: %v", step, it.ID[:6], it.Name, others, err)
			}
		case r < 11:
			b, err := os.ReadFile(p.files[lap].path)
			p.must(err)
			backups = append(backups, b)
			say("step %d: backup %d", step, len(backups)-1)
		case r < 13:
			if len(backups) > 0 {
				i := rnd.Intn(len(backups))
				p.must(os.WriteFile(p.files[lap].path, backups[i], 0o600))
				p.reopen(lap)
				if shared {
					p.reopen(p.third)
				}
				say("step %d: backup %d put back", step, i)
			}
		case r < 14:
			p.olderSave(lap)
			say("step %d: older save", step)
		case r < 15:
			p.writtenAnew(lap, func(all []secrets.Export) {
				rnd.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
			})
			say("step %d: written anew", step)
		case r < 16:
			if it, ok := pick(); ok {
				_, err := lap.RemoveSecret(p.u(lap), p.vault(lap), it.ID)
				if errors.Is(err, errNotSynced) {
					err = p.vault(lap).Remove(it.ID)
				}
				say("step %d: remove %s %s kept=%v: %v", step, it.ID[:6], it.Name, it.KeepHere, err)
			}
		case r < 17:
			if it, ok := pick(); ok && it.KeepHere {
				_, err := lap.LetSecretSync(p.u(lap), p.vault(lap), it.ID)
				if err == nil {
					// The user lets this item go: what it holds may sync, and
					// its earlier values too, where a backup brings them back
					// as this item.
					open[it.Value] = true
					for _, v := range keptVals[it.ID] {
						open[v] = true
					}
				}
				say("step %d: let go %s %s: %v", step, it.ID[:6], it.Name, err)
			}
		case r < 18:
			dall, _ := p.vault(p.desktop).Everything()
			if len(dall) > 0 {
				it := dall[rnd.Intn(len(dall))]
				v := fresh()
				_, err := p.vault(p.desktop).Put(it.Item, v)
				p.must(err)
				open[v] = true
				say("step %d: desktop edits %s -> %s", step, it.Name, v)
			}
		default:
			say("step %d: round", step)
		}
		p.round()
		now, _ := p.vault(lap).Everything()
		var st []string
		for _, e := range now {
			st = append(st, fmt.Sprintf("%s %s=%s kept=%v", e.ID[:6], e.Name, e.Value, e.KeepHere))
		}
		say("   laptop: %s", strings.Join(st, "; "))
		check(step)
		if c := len(now); c > 40 {
			t.Fatalf("seed %d step %d: the laptop has %d items\n%s", seed, step, c, strings.Join(log, "\n"))
		}
	}
	if os.Getenv("KAKEL_KEPT_SHOW") != "" {
		t.Log(strings.Join(log, "\n"))
	}
}

// An item kept here, with the others removing theirs, is taken out of the file
// by another program. A new item with its value is then kept here, and says so
// from the first settling; LetSecretSync lets it go for good, also after an
// older kakel saves the file.
func TestANewItemKeptForAGoneOnesValueIsLetGoForGood(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	gh := p.put(p.laptop, "GitHub", "one")
	p.round()
	_, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, false)
	p.must(err)
	p.change(p.laptop, "GitHub", "kept-gone")
	p.round()
	p.must(p.vault(p.laptop).Remove(gh.ID))
	p.round()
	bank := p.put(p.laptop, "Bank", "kept-gone")
	p.settle(p.laptop)
	if !p.keptHere(p.laptop, "Bank") {
		t.Errorf("Bank isn't shown kept here after the first settling")
	}
	p.round()
	p.nowhereBut("kept-gone", p.desktop, p.third)
	_, err = p.laptop.LetSecretSync(p.u(p.laptop), p.vault(p.laptop), bank.ID)
	p.must(err)
	p.round()
	p.olderSave(p.laptop)
	p.round()
	p.round()
	if p.keptHere(p.laptop, "Bank") || !p.hasValue(p.desktop, "kept-gone") {
		t.Errorf("Bank isn't let go for good: laptop %q kept %v, desktop %q", p.has(p.laptop), p.keptHere(p.laptop, "Bank"), p.has(p.desktop))
	}
}

// Row 27 with row 29: the others' copy of an item kept here comes back with a
// backup from before the item was, the user lets it sync, and types in it.
// Then a backup from after Keep here is put back, whose mark still says the
// kept item is that record. The kept item stays here, and the value typed in
// the record isn't hidden behind it: it is in the file.
func TestABackupDoesntHideAValueBehindAKeptItem(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "Mail", "m")
	p.round()
	before, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	gh := p.put(p.laptop, "GitHub", "one")
	p.round()
	_, err = p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
	p.must(err)
	p.change(p.laptop, "GitHub", "kept-secret")
	p.round()
	marked, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	p.must(os.WriteFile(p.files[p.laptop].path, before, 0o600))
	p.reopen(p.laptop)
	p.round()
	came, _ := p.item(p.laptop, "GitHub")
	_, err = p.laptop.LetSecretSync(p.u(p.laptop), p.vault(p.laptop), came.ID)
	p.must(err)
	p.change(p.laptop, "GitHub", "typed-in-theirs")
	p.round()
	p.must(os.WriteFile(p.files[p.laptop].path, marked, 0o600))
	p.reopen(p.laptop)
	p.round()
	p.round()
	if !p.hasValue(p.laptop, "typed-in-theirs") {
		t.Errorf("the value typed in the record is hidden behind the kept item: laptop %q", p.has(p.laptop))
	}
	if kept := p.keptValues(p.laptop); !slices.Equal(kept, []string{"kept-secret"}) {
		t.Errorf("the values of the items kept here are %q", kept)
	}
	p.nowhereBut("kept-secret", p.desktop, p.third)
	p.same([]string{"GitHub=typed-in-theirs", "Mail=m"}, p.desktop, p.third)
}
