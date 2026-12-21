package netmember

import (
	"errors"
	"fmt"
	"log"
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
		ks = append(ks, &playKakel{m: m})
	}
	members := func() []*Member {
		var out []*Member
		for _, k := range ks {
			out = append(out, k.m)
		}
		return out
	}
	typed := map[string]bool{}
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
		switch r := rnd.Intn(22); {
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
			if _, err := p.vault(k.m).Put(it.Item, value); err == nil {
				// Typed over here: the user saw it go.
				delete(typed, it.Value)
				typed[value] = true
				k.unsent = append(k.unsent, value)
			}
			if rnd.Intn(2) == 0 {
				settle(k)
			}
		case r < 10 && !k.locked && len(all) > 0:
			what = "a removal"
			it := all[rnd.Intn(len(all))]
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
			} else if err == nil {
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
			// Those still in it are still not sent.
			k.unsent = slices.DeleteFunc(k.unsent, func(v string) bool { return !inFile(v) })
			settle(k)
		case r < 17 && !k.locked && !k.off:
			what = "a stop in the middle of a save"
			dir := k.m.Dir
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
			for _, v := range slices.Concat(gone.unsent, gone.unpushed) {
				delete(typed, v)
			}
			ks = slices.DeleteFunc(ks, func(o *playKakel) bool { return o == gone })
			for _, o := range ks {
				p.syncPaced(o.m)
			}
			mendAll()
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
	// Each has the same.
	want := p.has(ks[0].m)
	p.same(want, members()...)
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
