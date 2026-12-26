package netmember

import (
	"errors"
	"fmt"
	"log"
	"maps"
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

// playKakel is one computer of the play.
type playKakel struct {
	m *Member
	// locked says its secrets are locked: it syncs, and settles and edits
	// nothing. off says that syncing is turned off here. away counts the steps
	// it doesn't sync yet.
	locked, off bool
	away        int
	// skew is how far its clock is off.
	skew time.Duration
	// backups are copies of its vault file, as they were.
	backups [][]byte
	// unsent are the values typed here that no settling sent yet, and unpushed
	// those a settling sent that no sync took to the hub yet.
	unsent, unpushed []string
	// here are the values typed in an item kept on this computer only: no
	// vault file may ever have one, and no other computer, until Let sync
	// lets the one it holds then go.
	here map[string]bool
}

// clockSkews are how far a computer's clock is off in the play: also more than
// the 30 days a removed item is kept, either way.
var clockSkews = []time.Duration{-40 * 24 * time.Hour, -3 * 24 * time.Hour, -time.Hour, 0, 0, 2 * time.Hour,
	2 * 24 * time.Hour, 40 * 24 * time.Hour}

// playSecrets plays steps steps with seed. typed are the values that must be
// somewhere at the end: in a vault file, or in Recently deleted.
func playSecrets(t *testing.T, seed int64, steps int) {
	said := &logged{}
	log.SetOutput(said)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	rnd := mrand.New(mrand.NewSource(seed))
	p := newSecretsPlay(t)
	p.letInAll()
	var ks []*playKakel
	for _, m := range p.all() {
		ks = append(ks, &playKakel{m: m, here: map[string]bool{}})
	}
	// keptNames are the names of items kept on one computer only, without what
	// a computer's name was put after: the others have another copy of each, or
	// none.
	keptNames := map[string]bool{}
	// leaked checks that no value kept on one computer is on another, or in
	// a vault file.
	leaked := func(step int, deep bool) {
		for _, k := range ks {
			if k.locked {
				continue
			}
			for _, e := range p.inFile(k.m) {
				if k.here[e.Value] {
					t.Fatalf("seed %d, step %d: a value kept on %s only is in its vault file, as %s", seed, step, k.m.Info.DeviceName, e.Name)
				}
			}
			for _, o := range ks {
				if o == k || len(k.here) == 0 {
					continue
				}
				all, err := p.vault(o.m).Everything()
				p.must(err)
				for _, e := range all {
					if k.here[e.Value] {
						t.Fatalf("seed %d, step %d: a value kept on %s only is on %s, as %s", seed, step, k.m.Info.DeviceName, o.m.Info.DeviceName, e.Name)
					}
				}
				if !deep {
					continue
				}
				for _, v := range removedValues(t, p, o.m) {
					if k.here[v] {
						t.Fatalf("seed %d: a value kept on %s only is in Recently deleted on %s", seed, k.m.Info.DeviceName, o.m.Info.DeviceName)
					}
				}
			}
		}
	}
	members := func() []*Member {
		var out []*Member
		for _, k := range ks {
			out = append(out, k.m)
		}
		return out
	}
	typed := map[string]bool{}
	// pubOf is the public key of the SSH key each passphrase came with.
	pubOf := map[string]string{}
	var names []string
	n := 0
	removedOne := false
	fresh := func(what string) string {
		n++
		return fmt.Sprintf("%s-%d-%d-%x", what, seed, n, rnd.Uint32())
	}
	// settle settles k as the app does: an error is for the user, and k goes on.
	settle := func(k *playKakel) {
		if k.locked || k.off {
			return
		}
		if _, err := k.m.SettleSecrets(p.u(k.m), p.vault(k.m)); err == nil {
			k.unpushed = append(k.unpushed, k.unsent...)
			k.unsent = nil
		}
	}
	sync := func(k *playKakel) {
		if c, err := k.m.Client(); err == nil {
			// What was sent is on the hub once nothing waits in the outbox: an
			// edit of a secret waits there while the hub holds another copy.
			if _, _, err := k.m.Sync(ctxOf(t), c, 0); err == nil {
				if out, err := k.m.Store.Outbox(); err == nil && len(out) == 0 {
					k.unpushed = nil
				}
			}
			c.Close()
		}
	}
	letIn := func(k *playKakel) bool {
		for _, by := range ks {
			if by == k || by.off {
				continue
			}
			p.syncPaced(k.m)
			p.must(paced(func() error {
				_, err := k.m.AskSecrets(ctxOf(t), p.u(k.m), k.m.SecretsNow())
				return err
			}))
			vk, err := k.m.VaultKeyOf(p.u(k.m))
			p.must(err)
			p.must(paced(func() error { return by.m.GiveSecrets(ctxOf(t), p.u(by.m), k.m.Info.Device, vk) }))
			for _, o := range ks {
				p.syncPaced(o.m)
			}
			return true
		}
		return false
	}
	mendAll := func() {
		for _, k := range ks {
			if !k.off {
				_ = paced(func() error {
					_, err := k.m.MendSecrets(ctxOf(t), p.u(k.m))
					return err
				})
			}
		}
	}
	// wallClock puts the wall clock back.
	wallClock := func() { nowIs.Store(nil) }
	t.Cleanup(wallClock)
	for step := range steps {
		k := ks[rnd.Intn(len(ks))]
		if skew := k.skew; skew != 0 {
			SetNow(func() time.Time { return time.Now().Add(skew) })
		}
		all, _ := p.vault(k.m).Everything()
		what := "nothing"
		switch r := rnd.Intn(26); {
		case r < 4 && !k.locked && rnd.Intn(3) == 0:
			// An SSH key: its passphrase is the value followed, and goes
			// with its key file wherever it goes.
			what = "a new SSH key"
			name, value := fresh("name"), fresh("value")
			raw := keyFile(t, value)
			if it, err := p.vault(k.m).PutSSHKey(secrets.Item{Name: name}, raw, value); err == nil {
				names = append(names, name)
				typed[value] = true
				pubOf[value] = it.Public
				k.unsent = append(k.unsent, value)
			}
			if rnd.Intn(2) == 0 {
				settle(k)
			}
		case r < 4 && !k.locked:
			what = "a new item"
			name, value := fresh("name"), fresh("value")
			if _, err := p.vault(k.m).Put(secrets.Item{Name: name, Kind: secrets.Password}, value); err == nil {
				names = append(names, name)
				typed[value] = true
				k.unsent = append(k.unsent, value)
			}
			if rnd.Intn(2) == 0 {
				settle(k)
			}
		case r < 8 && !k.locked && len(all) > 0:
			what = "an edit"
			it := all[rnd.Intn(len(all))]
			value := fresh("value")
			put := func() error { _, err := p.vault(k.m).Put(it.Item, value); return err }
			if it.Kind == secrets.SSHKey {
				// A new passphrase, and the file locked anew with it.
				what = "a new passphrase"
				put = func() error {
					_, err := p.vault(k.m).PutSSHKey(it.Item, relocked(t, it.Key, it.Value, value), value)
					if err == nil {
						pubOf[value] = it.Public
					}
					return err
				}
			}
			if err := put(); err == nil {
				// Typed over here: the user saw it go.
				delete(typed, it.Value)
				typed[value] = true
				k.unsent = append(k.unsent, value)
				if it.Here {
					k.here[value] = true
				}
			}
			if rnd.Intn(2) == 0 {
				settle(k)
			}
		case r < 10 && !k.locked && len(all) > 0:
			what = "a removal"
			it := all[rnd.Intn(len(all))]
			if it.Here {
				// Its value is on this computer only, and goes with it. No
				// copy of the vault file has it.
				delete(typed, it.Value)
			}
			if k.off {
				if p.vault(k.m).Remove(it.ID) == nil {
					delete(typed, it.Value)
				}
				break
			}
			if _, err := k.m.RemoveSecret(p.u(k.m), p.vault(k.m), it.ID); errors.Is(err, errNotSynced) {
				// Not synced yet: removed for good, as by the page.
				if p.vault(k.m).Remove(it.ID) == nil {
					delete(typed, it.Value)
				}
			} else if err == nil && !it.Here {
				// Remove of a synced item settles first. One of an item kept
				// here sends nothing, and settles nothing.
				k.unpushed = append(k.unpushed, k.unsent...)
				k.unsent = nil
			}
		case r < 12:
			what = "a lock or an unlock"
			k.locked = !k.locked
			if !k.locked {
				settle(k)
			}
		case r < 14:
			what = "away"
			k.away = rnd.Intn(8)
		case r < 15:
			what = "a backup"
			if b, err := os.ReadFile(p.files[k.m].path); err == nil {
				k.backups = append(k.backups, b)
			}
		case r < 16 && !k.locked && len(k.backups) > 0:
			what = "a backup put back"
			p.must(os.WriteFile(p.files[k.m].path, k.backups[rnd.Intn(len(k.backups))], 0o600))
			p.reopen(k.m)
			// What was typed here and never sent is lost with the file: the user
			// put it back.
			now, _ := p.vault(k.m).Everything()
			inFile := func(v string) bool {
				return slices.ContainsFunc(now, func(e secrets.Export) bool { return e.Value == v })
			}
			for _, v := range k.unsent {
				if !inFile(v) {
					delete(typed, v)
				}
			}
			// A kept value is in no copy of the vault file, and a backup of
			// it put back takes none away.
			for v := range k.here {
				if typed[v] && !inFile(v) {
					t.Fatalf("seed %d, step %d: a value kept on %s only is gone after a backup of its vault file was put back", seed, step, k.m.Info.DeviceName)
				}
			}
			// Those still in it are still not sent.
			k.unsent = slices.DeleteFunc(k.unsent, func(v string) bool { return !inFile(v) })
			settle(k)
		case r < 17 && !k.locked && !k.off:
			what = "a stop in the middle of a save"
			// The network's folder, or the vault file's, with the file of
			// the items kept here beside it.
			dir := filepath.Dir(k.m.Dir)
			if rnd.Intn(2) == 0 {
				dir = filepath.Dir(p.files[k.m].path)
			}
			stopped, _ := stopAfter(dir, rnd.Intn(6), nil, func() error {
				_, err := k.m.SettleSecrets(p.u(k.m), p.vault(k.m))
				if err == nil {
					k.unpushed = append(k.unpushed, k.unsent...)
					k.unsent = nil
				}
				return err
			})
			if stopped {
				p.reopen(k.m)
			}
		case r < 18 && !k.locked:
			what = "keys changed"
			if k.off {
				if letIn(k) {
					k.off = false
					mendAll()
					settle(k)
				}
				break
			}
			if slices.ContainsFunc(ks, func(o *playKakel) bool { return o != k && !o.off }) {
				p.must(paced(func() error { return k.m.TurnOffSecrets(ctxOf(t), p.u(k.m)) }))
				p.must(p.vault(k.m).StopSyncing(roster(t, k.m).Network, k.m.Info.Device))
				k.off = true
				for _, o := range ks {
					p.syncPaced(o.m)
				}
				mendAll()
			}
		case r < 19:
			what = "a clock moved"
			k.skew = clockSkews[rnd.Intn(len(clockSkews))]
		case r < 20 && !removedOne && !k.off && !k.locked && len(ks) > 2:
			// Another computer is lost, and k removes it. What was typed there
			// and never reached the hub is lost with it; what reached the hub
			// is not.
			gone := ks[rnd.Intn(len(ks))]
			if gone == k {
				break
			}
			what = "a computer removed: " + gone.m.Info.DeviceName
			removedOne = true
			u := p.u(k.m)
			p.must(paced(func() error {
				_, err := k.m.Remove(ctxOf(t), RemoveRequest{Device: gone.m.Info.Device, Admin: u.Admin, Vault: u.Vault})
				return err
			}))
			for _, v := range slices.Concat(gone.unsent, gone.unpushed, slices.Collect(maps.Keys(gone.here))) {
				delete(typed, v)
			}
			ks = slices.DeleteFunc(ks, func(o *playKakel) bool { return o == gone })
			for _, o := range ks {
				p.syncPaced(o.m)
			}
			mendAll()
		case r < 21 && !k.locked && !k.off && len(all) > 0:
			// Keep on this computer only, of a synced item; the others keep
			// theirs or not.
			it := all[rnd.Intn(len(all))]
			othersKeep := rnd.Intn(2) == 0
			if _, _, err := k.m.KeepSecretHere(p.u(k.m), p.vault(k.m), it.ID, othersKeep); err == nil {
				what = fmt.Sprintf("kept here (the others keep theirs: %v)", othersKeep)
				base, _, _ := strings.Cut(it.Name, " (")
				keptNames[base] = true
				k.unpushed = append(k.unpushed, k.unsent...)
				k.unsent = nil
			}
		case r < 22 && !k.locked:
			// An older kakel that had the file open saves it, without the
			// marks.
			what = "an older kakel saves"
			p.olderSave(k.m)
		case r < 23 && !k.locked && !k.off && slices.ContainsFunc(all, func(e secrets.Export) bool { return e.Here }):
			// Let sync of an item kept here, and now and then Keep here
			// again and an edit.
			kept := slices.DeleteFunc(slices.Clone(all), func(e secrets.Export) bool { return !e.Here })
			it := kept[rnd.Intn(len(kept))]
			if _, err := k.m.LetSecretSync(p.u(k.m), p.vault(k.m), it.ID); err != nil {
				what = "let sync: " + err.Error()
				break
			}
			what = "let sync"
			// What it holds now may go anywhere; what it held before, never.
			// Settled, it waits to be pushed, as what else wasn't sent.
			delete(k.here, it.Value)
			k.unpushed = append(k.unpushed, k.unsent...)
			k.unpushed = append(k.unpushed, it.Value)
			k.unsent = nil
			if rnd.Intn(2) == 1 {
				break
			}
			again, _, err := k.m.KeepSecretHere(p.u(k.m), p.vault(k.m), it.ID, rnd.Intn(2) == 0)
			if err != nil {
				what += ", keep here again: " + err.Error()
				break
			}
			what = "let sync, keep here again and an edit"
			value := fresh("value")
			it.ID = again
			if _, err := p.vault(k.m).Put(it.Item, value); err == nil {
				delete(typed, it.Value)
				typed[value] = true
				k.here[value] = true
			}
			settle(k)
		case r < 24 && !k.locked:
			what = "written anew by another program"
			p.writtenAnew(k.m, func(all []secrets.Export) {
				rnd.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
			})
		default:
			what = "a sync"
			if k.away > 0 {
				k.away--
				break
			}
			sync(k)
			if rnd.Intn(3) > 0 {
				settle(k)
			}
		}
		wallClock()
		t.Logf("step %d: %s at %s (clock off %v)", step, what, k.m.Info.DeviceName, k.skew)
		if f := os.Getenv("KAKEL_SECRETS_TRACE"); f != "" {
			// Each step, and every item after it, appended to the file f: to
			// follow an item through a seed that fails.
			var b strings.Builder
			fmt.Fprintf(&b, "step %d: %s at %s\n", step, what, k.m.Info.DeviceName)
			for _, o := range ks {
				if o.locked {
					fmt.Fprintf(&b, "   %s locked\n", o.m.Info.DeviceName)
					continue
				}
				all, _ := p.vault(o.m).Everything()
				for _, e := range all {
					fmt.Fprintf(&b, "   %s %s %s=%s kept=%v here=%v\n", o.m.Info.DeviceName, e.ID, e.Name, e.Value, e.Here, o.here[e.Value])
				}
				if os.Getenv("KAKEL_SECRETS_TRACE_MORE") != "" {
					if view, err := p.vault(o.m).SyncedView(roster(t, o.m).Network, o.m.Info.Device); err == nil {
						for _, mk := range view.State.Marks {
							fmt.Fprintf(&b, "   %s mark %s -> %s v=%s removed=%d\n", o.m.Info.DeviceName, mk.Item, mk.Record, mk.Version, mk.Removed)
						}
					}
				}
			}
			if fh, err := os.OpenFile(f, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
				_, _ = fh.WriteString(b.String())
				_ = fh.Close()
			}
		}
		leaked(step, false)
	}

	// All come back, are let in and unlocked, and settle.
	for _, k := range ks {
		k.locked, k.away = false, 0
		if k.off && letIn(k) {
			k.off = false
		}
	}
	mendAll()
	p.round(members()...)
	p.round(members()...)

	// Nothing typed is missing.
	have := map[string]bool{}
	for _, k := range ks {
		all, err := p.vault(k.m).Everything()
		p.must(err)
		for _, e := range all {
			have[e.Value] = true
		}
		for _, v := range removedValues(t, p, k.m) {
			have[v] = true
		}
	}
	for v := range typed {
		if !have[v] {
			t.Errorf("seed %d: the value %s is gone", seed, v)
		}
	}
	leaked(steps, true)
	// Each SSH key opens with its passphrase, and is the key it came with.
	p.pairsHold(pubOf, members()...)
	// Each has the same, but for the items kept on one computer only.
	synced := func(m *Member) []string {
		return slices.DeleteFunc(p.has(m), func(s string) bool {
			name, _, _ := strings.Cut(s, "=")
			base, _, _ := strings.Cut(name, " (")
			return keptNames[base]
		})
	}
	want := synced(ks[0].m)
	for _, k := range ks[1:] {
		if got := synced(k.m); !slices.Equal(got, want) {
			t.Errorf("%s has %q, not %q", k.m.Info.DeviceName, got, want)
		}
	}
	// Nothing secret is logged.
	out := said.String()
	for v := range typed {
		if strings.Contains(out, v) {
			t.Errorf("a value is in the log")
		}
	}
	for _, name := range names {
		if strings.Contains(out, name) {
			t.Errorf("a name is in the log")
		}
	}
}

// hasValue reports whether m's vault has an item with the value v.
func (p *secretsPlay) hasValue(m *Member, v string) bool {
	all, err := p.vault(m).Everything()
	p.must(err)
	return slices.ContainsFunc(all, func(e secrets.Export) bool { return e.Value == v })
}

// removedValues are the values in m's Recently deleted.
func removedValues(t *testing.T, p *secretsPlay, m *Member) []string {
	t.Helper()
	held, err := m.Store.RecordsOf(network.KindSecret)
	p.must(err)
	var out []string
	for _, sl := range held {
		c := heldOf(t, p, m, sl.ID)
		if c.is == copyOpen && c.ver.Gone && c.ver.Item != nil {
			out = append(out, c.ver.Item.Value)
		}
	}
	return out
}
