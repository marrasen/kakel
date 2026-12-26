package netmember

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	mrand "math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/newfile"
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
// marks, in the order order puts them. What is kept on m only isn't in it.
func (p *secretsPlay) writtenAnew(m *Member, order func([]secrets.Export)) {
	p.t.Helper()
	p.must(p.vault(m).StopSyncing(roster(p.t, m).Network, m.Info.Device))
	all := p.inFile(m)
	for _, it := range all {
		p.must(p.vault(m).Remove(it.ID))
	}
	order(all)
	for _, it := range all {
		var err error
		if it.Kind == secrets.SSHKey {
			// As the file had it: a key kept twice, with passphrases
			// changed apart, stays twice, as an import keeps it. Add SSH
			// Key, which refuses a key kept already, isn't another program.
			_, _, err = p.vault(m).Import([]secrets.Export{{Item: secrets.Item{Name: it.Name, Kind: secrets.SSHKey}, Value: it.Value, Key: it.Key}}, secrets.KeepBoth)
		} else {
			_, err = p.vault(m).Put(secrets.Item{Name: it.Name, Kind: it.Kind, User: it.User}, it.Value)
		}
		p.must(err)
	}
}

// Row 26: an item kept here, with the others keeping their copy, is changed
// here. Another item comes with its name and the value it had before Keep here
// (a copy the user made), and another program writes the vault file anew,
// again and again. The kept one stays here, the other syncs: the value kept
// here never goes, and no item piles up.
func TestAnItemWithTheKeptOnesEarlierValueDoesntTakeItsPlace(t *testing.T) {
	for _, oldFirst := range []bool{true, false} {
		t.Run(fmt.Sprint("the earlier value first ", oldFirst), func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			gh := p.put(p.laptop, "GitHub", "old-open")
			p.round()
			_, _, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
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
		if it.Here {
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
			p.put(p.laptop, "GitHub", "theirs-one")
			p.round()
			id := p.keep(p.laptop, "GitHub", true)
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
			_, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), id)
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
// where an older kakel saves the vault file, without its marks, before or after
// the first settling: the file of the items kept here is in the computer's
// private folder, not the network's.
func TestAKeptItemStaysHereAfterLeavingAndJoiningAgain(t *testing.T) {
	for _, how := range []string{"no older save", "an older save before the first settling", "an older save after it"} {
		t.Run(how, func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			gh := p.put(p.third, "GitHub", "one")
			p.round()
			_, _, err := p.third.KeepSecretHere(p.u(p.third), p.vault(p.third), gh.ID, true)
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

// No value typed in an item kept on this computer only may ever be on another,
// or in a vault file: the laptop edits, renames, keeps, lets go (and keeps
// again) and removes items, puts backups of the vault file back in any order,
// has an older kakel save the file and another program write it anew, makes
// two items with one value or one name, and the desktop edits, at random. In
// odd seeds the third shares the laptop's vault file, as a roaming profile
// does, and clicks too: Keep here on one and Remove on the other, and what it
// keeps here is its own. No item piles up. Set KAKEL_KEPT_SEEDS for more seeds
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

// exportRows is the export of v, written and read back as a file is.
func exportRows(t *testing.T, v *secrets.Vault) []secrets.Export {
	t.Helper()
	all, err := v.Everything()
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := secrets.WriteCSV(&buf, all); err != nil {
		t.Fatal(err)
	}
	rows, err := secrets.ReadCSV(&buf)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// openVaultAgain opens m's two files a second time, as another kakel on the
// same computer does.
func openVaultAgain(t *testing.T, p *secretsPlay, m *Member) *secrets.Vault {
	t.Helper()
	f := p.files[m]
	v, err := secrets.Open(f.path)
	p.must(err)
	v.KeepHereAt(f.here)
	p.must(v.Unlock([]ssh.Signer{f.signer}))
	return v
}

// playKept is one seed of TestNoValueKeptHereGoesToAnotherComputer.
func playKept(t *testing.T, seed int64, steps int) {
	rnd := mrand.New(mrand.NewSource(seed))
	p := newSecretsPlay(t)
	p.letInAll()
	lap := p.laptop
	shared := seed%2 == 1
	// Who clicks: the laptop, and where the third shares its vault file, the
	// third too.
	actors := []*Member{lap}
	if shared {
		shareFile(p, lap, p.third)
		actors = append(actors, p.third)
	}
	// forbid are, by value, the computer an item kept on it held the value
	// in; open are values typed into an item that isn't kept (or that Let
	// sync let go), which may go anywhere.
	forbid, open := map[string]*Member{}, map[string]bool{}
	var backups [][]byte
	// owed says, by computer, that the loss of its kept file was said and
	// not dismissed: it may be said again.
	owed := map[*Member]bool{}
	// backupKept says, for each backup, which computers kept items then.
	var backupKept []map[*Member]bool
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
	// And an SSH key, whose passphrase is a value as any.
	v := fresh()
	p.putKey(lap, "id_work", v)
	open[v] = true
	p.round()
	// check fails where a value kept on one computer is in a vault file, in
	// Recently deleted, or kept on another computer.
	check := func(step int) {
		for _, m := range p.all() {
			vals := removedValues(t, p, m)
			for _, e := range p.inFile(m) {
				vals = append(vals, e.Value)
			}
			all, err := p.vault(m).Everything()
			p.must(err)
			for _, e := range all {
				if e.Here && forbid[e.Value] != nil && forbid[e.Value] != m {
					vals = append(vals, e.Value)
				}
			}
			for _, v := range vals {
				if forbid[v] != nil && !open[v] {
					t.Fatalf("seed %d step %d: %s, kept on %s, is on %s\n%s", seed, step, v, forbid[v].Info.DeviceName, m.Info.DeviceName, strings.Join(log, "\n"))
				}
			}
		}
	}
	// edit types a new value in it, on me.
	edit := func(step int, me *Member, it secrets.Export) {
		v := fresh()
		var err error
		if it.Kind == secrets.SSHKey {
			_, err = p.vault(me).PutSSHKey(it.Item, relocked(t, it.Key, it.Value, v), v)
		} else {
			_, err = p.vault(me).Put(it.Item, v)
		}
		p.must(err)
		if it.Here {
			forbid[v] = me
		} else {
			open[v] = true
		}
		say("step %d: %s edits %s %s kept=%v -> %s", step, me.Info.DeviceName, it.ID[:6], it.Name, it.Here, v)
	}
	for step := range steps {
		me := actors[rnd.Intn(len(actors))]
		all, _ := p.vault(me).Everything()
		pick := func() (secrets.Export, bool) {
			if len(all) == 0 {
				return secrets.Export{}, false
			}
			return all[rnd.Intn(len(all))], true
		}
		switch r := rnd.Intn(25); {
		case r < 2:
			// A new item, now and then with a kept value or name.
			v, name := fresh(), names[rnd.Intn(3)]+fmt.Sprint(rnd.Intn(3))
			if it, ok := pick(); ok && rnd.Intn(2) == 0 {
				name = it.Name
			}
			if it, ok := pick(); ok && rnd.Intn(3) == 0 {
				v = it.Value
			}
			_, err := p.vault(me).Put(secrets.Item{Name: name, Kind: secrets.Password, User: "robin"}, v)
			p.must(err)
			open[v] = true
			say("step %d: %s new %s=%s", step, me.Info.DeviceName, name, v)
		case r < 6:
			if it, ok := pick(); ok {
				edit(step, me, it)
			}
		case r < 7:
			if it, ok := pick(); ok {
				it.Item.Name = names[rnd.Intn(3)] + fmt.Sprint(rnd.Intn(3))
				var err error
				if it.Kind == secrets.SSHKey {
					_, err = p.vault(me).PutDetails(it.Item)
				} else {
					_, err = p.vault(me).Put(it.Item, it.Value)
				}
				p.must(err)
				say("step %d: %s renames %s -> %s", step, me.Info.DeviceName, it.ID[:6], it.Item.Name)
			}
		case r < 9:
			if it, ok := pick(); ok {
				others := rnd.Intn(2) == 0
				id, _, err := me.KeepSecretHere(p.u(me), p.vault(me), it.ID, others)
				say("step %d: %s keeps %s %s others=%v: %v -> %s", step, me.Info.DeviceName, it.ID[:6], it.Name, others, err, id)
			}
		case r < 11:
			b, err := os.ReadFile(p.files[lap].path)
			p.must(err)
			backups = append(backups, b)
			// Who kept items then: the backup's note says so, and comes
			// back with it.
			keptThen := map[*Member]bool{}
			for _, m := range actors {
				now, _ := p.vault(m).Everything()
				keptThen[m] = slices.ContainsFunc(now, func(e secrets.Export) bool { return e.Here })
			}
			backupKept = append(backupKept, keptThen)
			say("step %d: backup %d", step, len(backups)-1)
		case r < 13:
			if len(backups) > 0 {
				i := rnd.Intn(len(backups))
				p.must(os.WriteFile(p.files[lap].path, backups[i], 0o600))
				// A computer that kept items when it was taken may be told
				// they are missing once its kept file is gone: the vault file
				// alone can't tell an old note from a loss.
				for m, k := range backupKept[i] {
					owed[m] = owed[m] || k
				}
				for _, m := range actors {
					p.reopen(m)
				}
				say("step %d: backup %d put back", step, i)
			}
		case r < 14:
			p.olderSave(me)
			say("step %d: older save on %s", step, me.Info.DeviceName)
		case r < 15:
			p.writtenAnew(me, func(all []secrets.Export) {
				rnd.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
			})
			say("step %d: written anew on %s", step, me.Info.DeviceName)
		case r < 16:
			if it, ok := pick(); ok {
				_, err := me.RemoveSecret(p.u(me), p.vault(me), it.ID)
				if errors.Is(err, errNotSynced) {
					err = p.vault(me).Remove(it.ID)
				}
				say("step %d: %s removes %s %s kept=%v: %v", step, me.Info.DeviceName, it.ID[:6], it.Name, it.Here, err)
			}
		case r < 17:
			it, ok := pick()
			if !ok || !it.Here {
				break
			}
			_, err := me.LetSecretSync(p.u(me), p.vault(me), it.ID)
			say("step %d: %s lets %s %s go: %v", step, me.Info.DeviceName, it.ID[:6], it.Name, err)
			if err != nil {
				break
			}
			// What it holds now may go anywhere: what it held before, while
			// kept, never.
			open[it.Value] = true
			if rnd.Intn(2) == 0 {
				break
			}
			// Let sync, then Keep here again, and type.
			p.round()
			again, _, err := me.KeepSecretHere(p.u(me), p.vault(me), it.ID, rnd.Intn(2) == 0)
			say("step %d: %s keeps %s again: %v -> %s", step, me.Info.DeviceName, it.ID[:6], err, again)
			if err == nil {
				it.ID, it.Here = again, true
				edit(step, me, it)
			}
		case r < 18 && shared:
			// Keep here on one computer of the shared file, and Remove of its
			// synced copy on the other.
			it, ok := pick()
			if !ok || it.Here {
				break
			}
			other := actors[0]
			if other == me {
				other = actors[1]
			}
			id, _, err := me.KeepSecretHere(p.u(me), p.vault(me), it.ID, rnd.Intn(2) == 0)
			say("step %d: %s keeps %s %s: %v -> %s", step, me.Info.DeviceName, it.ID[:6], it.Name, err, id)
			if err != nil {
				break
			}
			if rnd.Intn(2) == 0 {
				edit(step, me, secrets.Export{Item: secrets.Item{ID: id, Name: it.Name, Kind: it.Kind, User: it.User, Here: true}})
			}
			p.round()
			for _, e := range p.inFile(other) {
				if e.Name == it.Name {
					_, err := other.RemoveSecret(p.u(other), p.vault(other), e.ID)
					say("step %d: %s removes %s %s: %v", step, other.Info.DeviceName, e.ID[:6], e.Name, err)
				}
			}
		case r < 19:
			dall, _ := p.vault(p.desktop).Everything()
			if len(dall) > 0 {
				it := dall[rnd.Intn(len(dall))]
				v := fresh()
				var err error
				if it.Kind == secrets.SSHKey {
					_, err = p.vault(p.desktop).PutSSHKey(it.Item, relocked(t, it.Key, it.Value, v), v)
				} else {
					_, err = p.vault(p.desktop).Put(it.Item, v)
				}
				p.must(err)
				open[v] = true
				say("step %d: desktop edits %s -> %s", step, it.Name, v)
			}
		case r < 20:
			// The export read back in, now and then while the file of the
			// items kept here doesn't read: Keep both while there are few,
			// else Replace.
			if len(all) == 0 {
				// An export of nothing reads as nothing to keep.
				break
			}
			rows := exportRows(t, p.vault(me))
			dup := secrets.ReplaceThem
			if len(all) <= 6 && rnd.Intn(2) == 0 {
				dup = secrets.KeepBoth
			}
			unread := rnd.Intn(2) == 0
			here := p.files[me].here
			good, err := os.ReadFile(here)
			if unread && err == nil {
				p.must(os.WriteFile(here, []byte("{"), 0o600))
				p.reopen(me)
			}
			got, err := p.vault(me).ImportSecrets(rows, dup)
			p.must(err)
			if unread && good != nil {
				kept := 0
				for _, e := range rows {
					if e.Here {
						kept++
					}
				}
				if got.NotKept != kept {
					t.Fatalf("seed %d step %d: an import while the kept file doesn't read left out %d of %d kept", seed, step, got.NotKept, kept)
				}
				p.must(os.WriteFile(here, good, 0o600))
				p.reopen(me)
			}
			say("step %d: %s imports its export (%v, the kept file unread: %v): %+v", step, me.Info.DeviceName, dup, unread && good != nil, got)
		case r < 21:
			// Another kakel on the same two files, as kakel -serve beside the
			// app: it looks and types while this one moves an item.
			other := openVaultAgain(t, p, me)
			it, ok := pick()
			if !ok {
				break
			}
			var wg sync.WaitGroup
			once := false
			// The package's own Step (stopper) is called as ever, and put
			// back after.
			was := newfile.Step
			newfile.Step = func(path string) error {
				if path == p.files[me].path && !once {
					once = true
					wg.Go(func() {
						oall, err := other.Everything()
						if err != nil || len(oall) == 0 {
							return
						}
						e := oall[rnd.Intn(len(oall))]
						v := fresh()
						if _, err := other.Put(e.Item, v); err == nil {
							if e.Here {
								forbid[v] = me
							} else {
								open[v] = true
							}
							say("step %d: another kakel on %s edits %s kept=%v -> %s", step, me.Info.DeviceName, e.ID[:6], e.Here, v)
						}
					})
				}
				return was(path)
			}
			var err error
			others := rnd.Intn(2) == 0
			if it.Here {
				_, err = me.LetSecretSync(p.u(me), p.vault(me), it.ID)
			} else {
				_, _, err = me.KeepSecretHere(p.u(me), p.vault(me), it.ID, others)
			}
			wg.Wait()
			newfile.Step = was
			if it.Here && (err == nil || errors.Is(err, ErrSyncAfter)) {
				open[it.Value] = true
			}
			say("step %d: %s moves %s kept=%v while another kakel looks: %v", step, me.Info.DeviceName, it.ID[:6], it.Here, err)
		case r < 22:
			// The file of the items kept here deleted while kakel is closed:
			// what was kept is lost, and that is said.
			kept := slices.ContainsFunc(all, func(e secrets.Export) bool { return e.Here })
			p.vault(me).Lock()
			if err := os.Remove(p.files[me].here); err != nil && !errors.Is(err, os.ErrNotExist) {
				p.must(err)
			}
			p.reopen(me)
			line, _ := p.vault(me).HereNotice()
			// An earlier loss not dismissed is said again, and is true.
			if said := strings.Contains(line, "missing"); kept && !said || !kept && said && !owed[me] {
				t.Fatalf("seed %d step %d: %s kept items: %v, and says %q\n%s", seed, step, me.Info.DeviceName, kept, line, strings.Join(log, "\n"))
			}
			owed[me] = owed[me] || kept
			if strings.Contains(line, "missing") && rnd.Intn(2) == 0 {
				p.must(p.vault(me).DismissHereNotice())
				owed[me] = false
			}
			say("step %d: the kept file of %s deleted while closed: %q", step, me.Info.DeviceName, line)
		default:
			say("step %d: round", step)
		}
		p.round()
		for _, m := range actors {
			now, _ := p.vault(m).Everything()
			var st []string
			for _, e := range now {
				st = append(st, fmt.Sprintf("%s %s=%s kept=%v", e.ID[:6], e.Name, e.Value, e.Here))
			}
			say("   %s: %s", m.Info.DeviceName, strings.Join(st, "; "))
			if c := len(now); c > 40 {
				t.Fatalf("seed %d step %d: %s has %d items\n%s", seed, step, m.Info.DeviceName, c, strings.Join(log, "\n"))
			}
		}
		check(step)
	}
	if os.Getenv("KAKEL_KEPT_SHOW") != "" {
		t.Log(strings.Join(log, "\n"))
	}
}

// An item kept here, with the others removing theirs, is removed here. A new
// item the user makes with its value syncs, as any new item does: nothing is
// kept here by a value.
func TestANewItemWithARemovedKeptOnesValueSyncs(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	id := p.keep(p.laptop, "GitHub", false)
	p.change(p.laptop, "GitHub", "kept-gone")
	p.round()
	p.must(p.vault(p.laptop).Remove(id))
	p.round()
	p.put(p.laptop, "Bank", "kept-gone")
	p.round()
	p.olderSave(p.laptop)
	p.round()
	p.round()
	if p.keptHere(p.laptop, "Bank") {
		t.Errorf("Bank is kept here")
	}
	p.same([]string{"Bank=kept-gone"}, p.all()...)
}

// Row 27 with row 26: a backup of the vault file from before Keep here brings
// the synced item back beside the kept one, and the user types in it. Then a
// backup from after Keep here is put back, which hasn't the synced item: the
// value typed in the record isn't hidden, as the record was kept out of the
// file here. It is in the file, and the kept item stays here.
func TestABackupDoesntHideAValueBehindAKeptItem(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "Mail", "m")
	p.put(p.laptop, "GitHub", "one")
	p.round()
	before, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	id := p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "kept-secret")
	p.round()
	after, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	p.must(os.WriteFile(p.files[p.laptop].path, before, 0o600))
	p.reopen(p.laptop)
	p.round()
	var came secrets.Export
	for _, e := range p.inFile(p.laptop) {
		if e.Name == "GitHub" {
			came = e
		}
	}
	if came.ID == "" || came.ID == id {
		t.Fatalf("the backup didn't bring the synced GitHub back: %q", p.has(p.laptop))
	}
	_, err = p.vault(p.laptop).Put(came.Item, "typed-in-theirs")
	p.must(err)
	p.round()
	p.must(os.WriteFile(p.files[p.laptop].path, after, 0o600))
	p.reopen(p.laptop)
	p.round()
	p.round()
	if !p.hasValue(p.laptop, "typed-in-theirs") {
		t.Errorf("the value typed in the record is hidden: laptop %q", p.has(p.laptop))
	}
	if kept := p.keptValues(p.laptop); !slices.Equal(kept, []string{"kept-secret"}) {
		t.Errorf("the values of the items kept here are %q", kept)
	}
	p.nowhereBut("kept-secret", p.desktop, p.third)
	p.same([]string{"GitHub=typed-in-theirs", "Mail=m"}, p.desktop, p.third)
}
